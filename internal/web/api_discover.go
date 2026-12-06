package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FlanChanXwO/javdb-cli/internal/session"
	javdb "github.com/FlanChanXwO/javdb-cli/sdk"
)

// The home feed is a set of independent one-page reads, not a crawl. Each
// section is one upstream call with a fixed sort, so the whole feed costs the
// same as opening the browse tab a few times. Results are still cached: flipping
// between tabs, or coming back after a look at a detail page, must not re-ask
// upstream for the same eighteen posters.
const (
	discoverTTL      = 10 * time.Minute
	discoverLimit    = 18
	discoverMaxLimit = 30
	discoverMaxKeys  = 64
)

// discoverSection describes one row of the home feed. Browse-backed rows reuse
// the tag endpoint the browse tab already calls, only with a different sort, so
// the feed adds no upstream surface of its own; the ranking row reuses the
// ranking endpoint the rankings tab already calls.
type discoverSection struct {
	Sort    string
	Ranking bool
	Period  string
}

// discoverSections is the server-side allow-list: the UI may only ask for these
// names, so a typo comes back as a 400 instead of an unexpected upstream call.
var discoverSections = map[string]discoverSection{
	"release": {Sort: "release"},
	"update":  {Sort: "update"},
	"score":   {Sort: "score"},
	"hit":     {Sort: "hit"},
	"watched": {Sort: "watched_count"},
	"ranking": {Ranking: true, Period: "week"},
}

type discoverEntry struct {
	at    time.Time
	items []map[string]any
}

// discoverCache is a tiny TTL map. Feeds are read far more often than upstream
// can be asked politely, so the cache is the only thing standing between a user
// clicking "发现" ten times and ten identical crawls.
type discoverCache struct {
	mu sync.Mutex
	m  map[string]discoverEntry
}

func (c *discoverCache) get(key string, now time.Time) (discoverEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || now.Sub(e.at) >= discoverTTL {
		return discoverEntry{}, false
	}
	return e, true
}

func (c *discoverCache) put(key string, items []map[string]any, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]discoverEntry{}
	}
	// Expired keys go first; the size cap then bounds a long-lived server whose
	// user keeps switching zones and periods.
	for k, e := range c.m {
		if now.Sub(e.at) >= discoverTTL {
			delete(c.m, k)
		}
	}
	if len(c.m) >= discoverMaxKeys {
		var oldestKey string
		var oldest time.Time
		for k, e := range c.m {
			if oldestKey == "" || e.at.Before(oldest) {
				oldestKey, oldest = k, e.at
			}
		}
		delete(c.m, oldestKey)
	}
	c.m[key] = discoverEntry{at: now, items: items}
}

func (c *discoverCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

func discoverKey(section, zone, period string, limit int) string {
	return strings.Join([]string{section, zone, period, strconv.Itoa(limit)}, "|")
}

func clampDiscoverLimit(n int) int {
	if n <= 0 {
		return discoverLimit
	}
	if n > discoverMaxLimit {
		return discoverMaxLimit
	}
	return n
}

// handleDiscover serves one feed section. The UI asks per section instead of for
// the whole feed at once so the first row appears while the rest are still in
// flight, and so one failing section (a ranking that needs a valid token, say)
// does not blank the page.
func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := strings.ToLower(strings.TrimSpace(q.Get("section")))
	sec, ok := discoverSections[name]
	if !ok {
		writeError(w, http.StatusBadRequest, "section must be one of hit|release|score|update|watched|ranking")
		return
	}
	zone, ok := rankingZone(q.Get("zone"))
	if !ok {
		writeError(w, http.StatusBadRequest, "zone must be one of censored|uncensored|western|fc2")
		return
	}
	period := sec.Period
	if sec.Ranking {
		if period, ok = rankingPeriod(q.Get("period")); !ok {
			writeError(w, http.StatusBadRequest, "period must be one of day|week|month|year")
			return
		}
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	limit = clampDiscoverLimit(limit)

	key := discoverKey(name, zone, period, limit)
	now := time.Now()
	if q.Get("refresh") != "true" {
		if e, hit := s.discover.get(key, now); hit {
			writeJSON(w, http.StatusOK, map[string]any{
				"section": name, "zone": zone, "period": period,
				"cached": true, "fetched_at": e.at.UTC().Format(time.RFC3339),
				"items": nonNil(e.items),
			})
			return
		}
	}

	items, err := s.loadDiscoverSection(r.Context(), sec, zone, period, limit)
	if err != nil {
		s.logf("error", "推荐区块「%s」加载失败：%v", name, err)
		writeAPIError(w, err)
		return
	}
	s.discover.put(key, items, now)
	writeJSON(w, http.StatusOK, map[string]any{
		"section": name, "zone": zone, "period": period,
		"cached": false, "items": nonNil(items),
	})
}

func (s *Server) loadDiscoverSection(ctx context.Context, sec discoverSection, zone, period string, limit int) ([]map[string]any, error) {
	if sec.Ranking {
		res, err := upstreamRead(s, ctx, func(c *session.Client) (javdb.SearchResult, error) {
			return c.RankingsMovies(ctx, zone, period)
		})
		if err != nil {
			return nil, err
		}
		// The ranking endpoint returns its whole board (60 rows), while a feed row
		// is one screen tall. Trimming here keeps the payload and the row honest
		// about the requested size; "查看更多" opens the full board.
		items := res.Named("movies")
		if len(items) > limit {
			items = items[:limit]
		}
		return items, nil
	}
	res, err := upstreamRead(s, ctx, func(c *session.Client) (javdb.SearchResult, error) {
		return c.Browse(ctx, javdb.BrowseOptions{
			Zone: zone, Sort: sec.Sort, Order: "desc", Page: 1, Limit: limit,
		})
	})
	if err != nil {
		return nil, err
	}
	return res.Movies(), nil
}
