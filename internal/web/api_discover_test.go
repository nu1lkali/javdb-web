package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The feed may only ask upstream for sorts the browse endpoint actually
// supports; a typo here would silently return an empty row.
func TestDiscoverSectionsUseSupportedSorts(t *testing.T) {
	allowed := map[string]bool{
		"release": true, "update": true, "score": true, "hit": true, "watched_count": true,
	}
	for name, sec := range discoverSections {
		if sec.Ranking {
			if sec.Period != "week" {
				t.Fatalf("section %q: ranking period = %q, want week", name, sec.Period)
			}
			continue
		}
		if !allowed[sec.Sort] {
			t.Fatalf("section %q: unsupported sort %q", name, sec.Sort)
		}
	}
}

func TestClampDiscoverLimit(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, discoverLimit}, {-5, discoverLimit}, {1, 1},
		{discoverMaxLimit, discoverMaxLimit}, {discoverMaxLimit + 1, discoverMaxLimit},
	}
	for _, tc := range cases {
		if got := clampDiscoverLimit(tc.in); got != tc.want {
			t.Fatalf("clampDiscoverLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// A cached section must expire on its own, otherwise a feed left open for a day
// would keep serving yesterday's posters after a manual refresh failed once.
func TestDiscoverCacheExpires(t *testing.T) {
	c := &discoverCache{}
	now := time.Now()
	key := discoverKey("release", "censored", "", discoverLimit)
	c.put(key, []map[string]any{{"id": "a"}}, now)

	if _, ok := c.get(key, now.Add(discoverTTL-time.Second)); !ok {
		t.Fatal("entry should still be fresh just before the TTL")
	}
	if _, ok := c.get(key, now.Add(discoverTTL)); ok {
		t.Fatal("entry must expire at the TTL")
	}
	if c.size() != 1 {
		t.Fatalf("expired read must not mutate the map, size = %d", c.size())
	}
}

// Zones and periods are separate feeds; sharing one key would show a 无码 row
// under the 有码 tab.
func TestDiscoverKeySeparatesZoneAndPeriod(t *testing.T) {
	keys := []string{
		discoverKey("hit", "censored", "", discoverLimit),
		discoverKey("hit", "uncensored", "", discoverLimit),
		discoverKey("ranking", "censored", "week", discoverLimit),
		discoverKey("ranking", "censored", "month", discoverLimit),
		discoverKey("hit", "censored", "", discoverLimit+1),
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Fatalf("duplicate cache key %q", k)
		}
		seen[k] = true
	}
}

// The map is pruned on write: expired rows go first, and a size cap keeps a
// long-lived server from accumulating feeds for every zone and period.
func TestDiscoverCachePrunesExpired(t *testing.T) {
	c := &discoverCache{}
	now := time.Now()
	c.put(discoverKey("hit", "censored", "", 18), []map[string]any{{"id": "old"}}, now)
	c.put(discoverKey("score", "censored", "", 18), []map[string]any{{"id": "new"}}, now.Add(discoverTTL))

	if c.size() != 1 {
		t.Fatalf("expired entry should be pruned on write, size = %d", c.size())
	}
	if _, ok := c.get(discoverKey("hit", "censored", "", 18), now.Add(discoverTTL)); ok {
		t.Fatal("pruned entry must not be readable")
	}
}

func TestDiscoverCacheEvictionKeepsNewest(t *testing.T) {
	c := &discoverCache{}
	now := time.Now()
	for i := 0; i <= discoverMaxKeys; i++ {
		c.put(discoverKey("hit", "censored", "", i+1), []map[string]any{{"id": i}}, now.Add(time.Duration(i)*time.Second))
	}
	if c.size() > discoverMaxKeys {
		t.Fatalf("cache size = %d, want <= %d", c.size(), discoverMaxKeys)
	}
	newest := discoverKey("hit", "censored", "", discoverMaxKeys+1)
	if _, ok := c.get(newest, now.Add(time.Duration(discoverMaxKeys)*time.Second)); !ok {
		t.Fatal("the newest entry must survive eviction")
	}
}

// Bad parameters are rejected before any upstream call, so a typo in the UI
// surfaces as a clear 400 instead of a confusing empty row.
func TestHandleDiscoverRejectsInvalidParams(t *testing.T) {
	cases := []struct{ query, want string }{
		{"?section=nope&zone=censored", "section must be one of"},
		{"?section=hit&zone=mars", "zone must be one of"},
		{"?section=ranking&zone=censored&period=someday", "period must be one of"},
	}
	for _, tc := range cases {
		s := &Server{discover: &discoverCache{}}
		w := httptest.NewRecorder()
		s.handleDiscover(w, httptest.NewRequest("GET", "/api/discover"+tc.query, nil))
		if w.Code != 400 {
			t.Fatalf("%s: status = %d, want 400", tc.query, w.Code)
		}
		if body := w.Body.String(); !strings.Contains(body, tc.want) {
			t.Fatalf("%s: body = %s, want it to mention %q", tc.query, body, tc.want)
		}
	}
}
