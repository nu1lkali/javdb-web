package web

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nu1lkali/javdb-web/internal/session"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

// exportPageSize is the page size used when collecting every page of a result
// set for export. It is intentionally larger than the UI page size to reduce
// the number of round trips to the upstream API.
const exportPageSize = 100

// exportMaxPages is a hard safety cap so a broken upstream response cannot make
// the recursive collector loop forever.
const exportMaxPages = 500

// ---------- Magnet classification rules ----------
// Ported from the user's javbus_monthly_magnets.py reference script:
//   - largest magnet: max numeric size, chosen locally (never trust sortBy)
//   - Chinese subtitle magnet: cnsub flag, keyword in title, or code suffix
//   - LTX magnet: standalone "LTX" token in the title

var exportSubKeywords = []string{
	"中文字幕", "中字", "蓝光中字", "中字无修", "中字高清",
	"简中", "繁中", "简体", "繁体", "中文", "字幕", "chinese-sub", "chs", "cht",
}

// RE2 has no lookahead, so the trailing boundary is consumed instead of asserted.
var exportSubSuffixRe = regexp.MustCompile(`(?i)^[-_\s]?(?:ch|uc|cn|c)(?:[-_.\s)\]】（(（]|$)`)
var exportCodeRe = regexp.MustCompile(`(?i)([a-z]+)[-_]?(\d+)`)

func exportToStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	}
	return ""
}

func exportToBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t == "true" || t == "1"
	}
	return false
}

func exportMagnetSize(m map[string]any) int64 {
	switch t := m["size"].(type) {
	case float64:
		return int64(t)
	case int:
		return int64(t)
	case int64:
		return t
	case json.Number:
		n, _ := t.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}

func exportFormatSizeMB(n int64) string {
	if n <= 0 {
		return "-"
	}
	if n >= 1024 {
		return fmt.Sprintf("%.2f GB", float64(n)/float64(1024))
	}
	return fmt.Sprintf("%d MB", n)
}

func exportNormalizeCode(mid string) string {
	m := exportCodeRe.FindStringSubmatch(strings.ReplaceAll(mid, "_", "-"))
	if m == nil {
		return strings.ToLower(mid)
	}
	return strings.ToLower(m[1]) + "-" + m[2]
}

func exportIsChineseSubtitle(name, number string, cnsub bool) bool {
	if cnsub {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, k := range exportSubKeywords {
		if strings.Contains(low, k) {
			return true
		}
	}
	// Suffix form: DANDYA-053-C / JUQ-434-UC / ABC-123_CH
	flat := strings.NewReplacer("_", "-", " ", "-").Replace(low)
	base := exportNormalizeCode(number)
	if base != "" {
		if idx := strings.Index(flat, base); idx >= 0 {
			tail := flat[idx+len(base):]
			if exportSubSuffixRe.MatchString(tail) {
				return true
			}
		}
	}
	return false
}

func exportIsASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// exportIsLtx reports whether name contains "LTX" as a standalone token,
// matching the reference script's (?<![A-Za-z])LTX(?![A-Za-z]) rule.
func exportIsLtx(name string) bool {
	low := strings.ToLower(name)
	for i := 0; i+3 <= len(low); {
		j := strings.Index(low[i:], "ltx")
		if j < 0 {
			return false
		}
		abs := i + j
		beforeOK := abs == 0 || !exportIsASCIILetter(low[abs-1])
		afterOK := abs+3 == len(low) || !exportIsASCIILetter(low[abs+3])
		if beforeOK && afterOK {
			return true
		}
		i = abs + 3
	}
	return false
}

// exportPickLargest returns the largest magnet by size among items satisfying
// pred, together with the number of matching magnets.
func exportPickLargest(items []map[string]any, pred func(map[string]any) bool) (map[string]any, int) {
	var best map[string]any
	var bestSize int64 = -1
	count := 0
	for _, m := range items {
		if pred != nil && !pred(m) {
			continue
		}
		count++
		sz := exportMagnetSize(m)
		if best == nil || sz > bestSize {
			best = m
			bestSize = sz
		}
	}
	return best, count
}

// ---------- Recursive collection ----------

// handleExportAll collects every page of a result set and returns the merged,
// de-duplicated items in one response so the browser can export a single Excel.
func (s *Server) handleExportAll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string            `json:"source"`
		Params map[string]string `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if req.Source == "" {
		writeError(w, http.StatusBadRequest, "source is required")
		return
	}
	if req.Params == nil {
		req.Params = map[string]string{}
	}
	// Take the same batch lock as background tasks: a synchronous export must
	// never run concurrently with a queued job or another direct export.
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	items, pages, err := s.exportCollectAll(r.Context(), req.Source, req.Params)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": nonNil(items),
		"total": len(items),
		"pages": pages,
	})
}

// exportCollectPage fetches one page with the next rotating account. A token
// rejected upstream parks that account for a while, so a long crawl does not
// keep retrying a dead one.
func (s *Server) exportCollectPage(ctx context.Context, source string, p map[string]string, page, limit int) ([]map[string]any, error) {
	c := s.upstream()
	items, err := s.exportCollectPageWith(c, ctx, source, p, page, limit)
	if err != nil {
		s.coolIfRejected(c, err)
	}
	return items, err
}

func (s *Server) exportCollectPageWith(c *session.Client, ctx context.Context, source string, p map[string]string, page, limit int) ([]map[string]any, error) {
	switch source {
	case "search":
		opt := javdb.SearchOptions{
			Page: page, Limit: limit, Zone: p["zone"], Sort: p["sort"],
			FilterBy: p["filter_by"], Type: p["type"],
		}
		res, err := c.Search(ctx, p["q"], opt)
		if err != nil {
			return nil, err
		}
		if opt.Type == "" || opt.Type == "movie" {
			return res.Movies(), nil
		}
		return res.Named(searchTypeKey(opt.Type)), nil
	case "browse":
		opt := javdb.BrowseOptions{
			Page: page, Limit: limit, Zone: p["zone"], Year: p["year"],
			Month: p["month"], Sort: p["sort"], Order: p["order"],
		}
		if v := p["tag"]; v != "" {
			opt.TagIDs = strings.Split(v, ",")
		}
		res, err := c.Browse(ctx, opt)
		if err != nil {
			return nil, err
		}
		return res.Movies(), nil
	case "list-movies", "entity":
		kind := p["kind"]
		if kind == "" {
			kind = "list"
		}
		res, err := c.EntityMovies(ctx, kind, p["id"], javdb.EntityMoviesOptions{
			Zone: p["zone"], Page: page, Limit: limit, Sort: p["sort"], Order: p["order"],
		})
		if err != nil {
			return nil, err
		}
		return res.Movies(), nil
	case "related-lists":
		res, err := c.RelatedLists(ctx, p["id"], page, limit)
		if err != nil {
			return nil, err
		}
		return res.Named("lists"), nil
	case "my-lists":
		res, err := s.client.MyLists(ctx, page, limit, p["sort_by"])
		if err != nil {
			return nil, err
		}
		return res.Named("lists"), nil
	case "top250":
		from, _ := strconv.Atoi(p["from"])
		res, err := c.Top250(ctx, p["zone"], p["year"], from, page, limit, p["ignore_watched"] == "true")
		if err != nil {
			return nil, err
		}
		return res.Named("movies"), nil
	case "rankings":
		switch p["kind"] {
		case "actors":
			res, err := c.RankingsActors(ctx, p["period"])
			if err != nil {
				return nil, err
			}
			return res.Named("actors"), nil
		case "playback":
			res, err := c.RankingsPlayback(ctx, p["filter_by"], p["period"])
			if err != nil {
				return nil, err
			}
			return res.Named("movies"), nil
		default:
			res, err := c.RankingsMovies(ctx, p["type"], p["period"])
			if err != nil {
				return nil, err
			}
			return res.Named("movies"), nil
		}
	case "user":
		var items []map[string]any
		var err error
		switch p["kind"] {
		case "watched":
			items, err = s.client.WatchedMovies(ctx)
		case "want":
			items, err = s.client.WantMovies(ctx)
		case "recent":
			items, err = s.client.RecentViewed(ctx)
		default:
			items, err = s.client.Collected(ctx, p["kind"])
		}
		return items, err
	default:
		return nil, fmt.Errorf("unknown export source: %s", source)
	}
}

func (s *Server) exportCollectAll(ctx context.Context, source string, p map[string]string) ([]map[string]any, int, error) {
	all := make([]map[string]any, 0)
	seen := map[string]bool{}
	pages := 0
	// Caller may tune the delay window, but waitOrDone clamps both bounds up to
	// minRequestInterval so the safe floor can never be bypassed. The window is
	// installed as the live pace so a mid-run change applies to this loop.
	delayMin, delayMax := resolveDelayRange(p)
	s.setPace(delayMin, delayMax)
	// The upstream caps every page at 50 items regardless of the requested
	// limit, so we cannot stop based on len(items) < exportPageSize. Instead we
	// keep paging until a page yields no new (unseen) items, with a hard cap.
	stalePages := 0
	for page := 1; page <= exportMaxPages; page++ {
		// Pace page requests like a human flipping through pages.
		if page > 1 {
			if err := s.waitPace(ctx); err != nil {
				return nil, pages, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, pages, err
		}
		items, err := s.exportCollectPage(ctx, source, p, page, exportPageSize)
		if err != nil {
			// Never hand back a partial set as if it were complete: the caller
			// turns an error into a failed task, so the user is not misled.
			if len(all) > 0 {
				return nil, pages, fmt.Errorf("第 %d 页获取失败（已收集 %d 条）: %w", page, len(all), err)
			}
			return nil, pages, err
		}
		pages++
		if len(items) == 0 {
			return all, pages, nil
		}
		newCount := 0
		for _, it := range items {
			id := exportToStr(it["id"])
			if id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			all = append(all, it)
			newCount++
		}
		// These sources return their complete data in a single response.
		if source == "user" || source == "rankings" {
			return all, pages, nil
		}
		// A page with no new items means we have reached the end (or upstream
		// started repeating the last page). Two consecutive such pages is safe.
		if newCount == 0 {
			stalePages++
			if stalePages >= 2 {
				return all, pages, nil
			}
		} else {
			stalePages = 0
		}
	}
	// Hitting the page cap means the collection is provably incomplete.
	return nil, pages, fmt.Errorf("已达到页数上限 %d，导出可能不完整，请缩小范围后重试", exportMaxPages)
}

// ---------- Magnet export ----------

// magnetExportRow is one movie's magnet decision, ready for the Excel export.
type magnetExportRow struct {
	Number      string `json:"number"`
	Title       string `json:"title"`
	ReleaseDate string `json:"release_date"`
	Score       string `json:"score"`
	Duration    string `json:"duration"`
	Source      string `json:"source"`
	MagnetCount int    `json:"magnet_count"`
	MaxTitle    string `json:"max_title"`
	MaxSize     string `json:"max_size"`
	MaxLink     string `json:"max_link"`
	SubCount    int    `json:"sub_count"`
	SubTitle    string `json:"sub_title"`
	SubSize     string `json:"sub_size"`
	SubLink     string `json:"sub_link"`
	LtxCount    int    `json:"ltx_count"`
	LtxTitle    string `json:"ltx_title"`
	LtxSize     string `json:"ltx_size"`
	LtxLink     string `json:"ltx_link"`
	// ED2K is a separate resource kind, not a torrent edition: it is recorded
	// beside the magnets instead of competing with them for the "kept" slot.
	Ed2kCount int    `json:"ed2k_count"`
	Ed2kTitle string `json:"ed2k_title"`
	Ed2kSize  string `json:"ed2k_size"`
	Ed2kLink  string `json:"ed2k_link"`
	Status    string `json:"status"`
	// Kept is the edition this run decided to keep, and KeptLink its magnet.
	// A movie without the requested edition falls back to the main magnet and
	// says so here, so the Excel column is never a silent lie.
	Kept     string `json:"kept"`
	KeptLink string `json:"kept_link"`
	fallback bool
}

// magnetResources is what one movie actually offers upstream: torrent magnets
// and, when the extended endpoint answered, ED2K resources.
type magnetResources struct {
	Magnets []map[string]any
	Ed2k    []map[string]any
	// Extended records whether the v2 endpoint answered. It is reported so a
	// run that silently fell back to v1 is visible in the task note.
	Extended bool
}

// resourceKind classifies one v2 entry. v1 records carry no type but always have
// a hash, which is treated as a torrent.
func resourceKind(m map[string]any) string {
	t := strings.ToLower(strings.TrimSpace(exportToStr(m["type"])))
	u := strings.ToLower(strings.TrimSpace(exportToStr(m["url"])))
	switch {
	case t == "ed2k", strings.HasPrefix(u, "ed2k://"):
		return "ed2k"
	case t == "magnet", strings.HasPrefix(u, "magnet:"):
		return "magnet"
	case t == "" && exportToStr(m["hash"]) != "":
		return "magnet"
	}
	return t
}

// splitResources groups entries by kind and drops anything unrecognised.
func splitResources(items []map[string]any) magnetResources {
	out := magnetResources{}
	for _, m := range items {
		switch resourceKind(m) {
		case "ed2k":
			out.Ed2k = append(out.Ed2k, m)
		case "magnet":
			out.Magnets = append(out.Magnets, m)
		}
	}
	return out
}

// fetchMagnetResources reads the extended endpoint and falls back to the classic
// one. The extended read is preferred because it carries ED2K resources at no
// extra request; the fallback keeps a movie usable when v2 is unavailable.
func (s *Server) fetchMagnetResources(ctx context.Context, client *session.Client, id string) (magnetResources, error) {
	bundle, err := client.MovieMagnetsEx(ctx, id)
	if err == nil {
		raw := make([]map[string]any, 0, len(bundle["magnets"]))
		for _, group := range bundle {
			raw = append(raw, group...)
		}
		res := splitResources(raw)
		res.Extended = true
		if len(res.Magnets) > 0 || len(res.Ed2k) > 0 {
			return res, nil
		}
	}
	magnets, v1Err := client.MovieMagnets(ctx, id)
	if v1Err != nil {
		if err != nil {
			return magnetResources{}, err
		}
		return magnetResources{}, v1Err
	}
	res := splitResources(magnets)
	if len(res.Magnets) == 0 {
		res.Magnets = magnets
	}
	return res, nil
}

// ed2kURI returns the link of an ED2K resource. The v2 entry stores it in url;
// older records only expose the encoded keepshare target, which is not a usable
// link and is therefore ignored.
func ed2kURI(m map[string]any) string {
	u := strings.TrimSpace(exportToStr(m["url"]))
	if strings.HasPrefix(strings.ToLower(u), "ed2k://") {
		return u
	}
	return ""
}

// Magnet version preference. A movie can have a main magnet plus a Chinese
// subtitled edition and/or an LTX leak; the user picks one to keep for the whole
// run, which keeps the exported list to one link per title.
const (
	preferMax   = "max"
	preferCnsub = "cnsub"
	preferLtx   = "ltx"
	preferEd2k  = "ed2k"
	preferAll   = "all"
)

// exportNormalizePrefer accepts a few spellings and defaults to the main magnet,
// so an older client that sends nothing keeps the previous behaviour.
func exportNormalizePrefer(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case preferCnsub, "sub", "cn", "chinese":
		return preferCnsub
	case preferLtx:
		return preferLtx
	case preferEd2k, "ed2k优先":
		return preferEd2k
	case preferAll:
		return preferAll
	default:
		return preferMax
	}
}

// minRequestInterval is the hard floor for gaps between upstream requests in
// batch exports. It is intentionally conservative to look like a normal human
// browsing session and avoid triggering anti-scraping protections. Front-end
// values are clamped up to this value and never down.
const minRequestInterval = 4 * time.Second

// maxRequestInterval bounds user input. Without it a huge millisecond value
// could overflow duration arithmetic (and stall a task for years).
const maxRequestInterval = 10 * time.Minute

// parseDelayMs reads a millisecond delay from task params. Missing, malformed
// or non-positive values collapse to zero so the caller can apply defaults.
func parseDelayMs(raw string) time.Duration {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v <= 0 {
		return 0
	}
	return time.Duration(v) * time.Millisecond
}

// resolveDelayRange turns the user-supplied window into a safe [min,max] pair.
// delay_ms stays supported as a fallback for older clients that only send one
// value. Both bounds are clamped into [minRequestInterval, maxRequestInterval],
// and a max below the min collapses to min, so no caller can talk the server
// into going faster than the floor (or slower than a sane ceiling).
func resolveDelayRange(p map[string]string) (time.Duration, time.Duration) {
	minDelay := parseDelayMs(p["delay_min_ms"])
	if minDelay == 0 {
		minDelay = parseDelayMs(p["delay_ms"])
	}
	maxDelay := parseDelayMs(p["delay_max_ms"])
	if minDelay < minRequestInterval {
		minDelay = minRequestInterval
	}
	if maxDelay < minDelay {
		maxDelay = minDelay
	}
	if minDelay > maxRequestInterval {
		minDelay = maxRequestInterval
	}
	if maxDelay > maxRequestInterval {
		maxDelay = maxRequestInterval
	}
	if maxDelay < minDelay {
		maxDelay = minDelay
	}
	return minDelay, maxDelay
}

// randomDelay picks a uniformly random gap inside [minD,maxD], with the lower
// bound always raised to the pacing floor. Kept separate from the sleep so the
// distribution can be tested without real waiting.
func randomDelay(minD, maxD time.Duration) time.Duration {
	if minD < minRequestInterval {
		minD = minRequestInterval
	}
	if maxD < minD {
		maxD = minD
	}
	if spread := maxD - minD; spread > 0 {
		return minD + time.Duration(rand.Int63n(int64(spread)+1))
	}
	return minD
}

// waitOrDone sleeps a random gap inside the window and returns early if ctx is
// canceled. The returned error lets the collector stop immediately instead of
// firing one more upstream request after a cancel.
func waitOrDone(ctx context.Context, minD, maxD time.Duration) error {
	select {
	case <-time.After(randomDelay(minD, maxD)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// MagnetExportStats summarizes a magnet export run.
type MagnetExportStats struct {
	Total    int `json:"total"`
	Success  int `json:"success"`
	WithSub  int `json:"with_sub"`
	WithLtx  int `json:"with_ltx"`
	WithEd2k int `json:"with_ed2k"`
	// Extended counts movies read through the extended endpoint. A run where it
	// stays near zero means ED2K was unavailable and v1 was used instead.
	Extended int `json:"extended"`
	// Resumed counts movies served from the per-list checkpoint without any
	// upstream request this run.
	Resumed int `json:"resumed"`
	// Fallback counts movies that lacked the requested edition and were kept as
	// the main magnet instead.
	Fallback int `json:"fallback"`
	Errors   int `json:"errors"`
	// AbortReason is set when the run stopped early because upstream kept
	// failing. A caller must treat the result as incomplete.
	AbortReason string `json:"abort_reason,omitempty"`
}

// magnetErrorBudget is how many movies may fail in a row before a run gives up.
// One broken movie is data (no magnets); eight in a row is an account or network
// problem, and continuing would only burn requests.
const magnetErrorBudget = 8

// runMagnetsExport fetches magnets for each collected item and applies the
// classification rules. progress(done, total) is called after each movie so
// async tasks can report a live progress bar.
// magnetIndexScope identifies the per-list checkpoint a magnet run reads and
// writes. An empty Scope disables persistence (for one-off manual exports).
type magnetIndexScope struct {
	Dimension string
	Scope     string
	Label     string
}

func (s *Server) runMagnetsExport(ctx context.Context, items []crawlItem, prefer, source string, delayMin, delayMax time.Duration, index *magnetIndexScope, progress func(done, total int)) ([]magnetExportRow, MagnetExportStats) {
	rows := make([]magnetExportRow, 0, len(items))
	prefer = exportNormalizePrefer(prefer)
	// Start from the requested window, then keep re-reading it: the magnet pass
	// is the long part of a crawl, so this is where a live delay change matters
	// most.
	s.setPace(delayMin, delayMax)
	total := len(items)
	consecutiveErrors := 0
	extended := 0
	resumed := 0
	var abortReason string
	var cached map[string]magnetExportRow
	if s.magnetIndex != nil && index != nil && index.Dimension != "" && index.Scope != "" {
		cached = s.magnetIndex.load(index.Dimension, index.Scope)
		if len(cached) > 0 {
			s.logf("info", "断点续传：该清单已抓取 %d 部，本次跳过已抓取并只补剩余部分", len(cached))
		}
	}
	for idx, item := range items {
		if ctx.Err() != nil {
			break
		}
		row := magnetExportRow{
			Number:      item.Number,
			Title:       item.Title,
			ReleaseDate: item.ReleaseDate,
			Score:       item.Score,
			Duration:    item.Duration,
			Source:      source,
			Status:      "ok",
		}
		if item.ID == "" {
			row.Status = "skip: no id"
			rows = append(rows, row)
			if progress != nil {
				progress(idx+1, total)
			}
			continue
		}

		// A movie already fetched for this list (possibly under another account
		// before a risk-control stop) is reused as-is: no upstream request and no
		// pacing wait, so resuming 200 done + 300 left only pays for the 300.
		if cached != nil {
			if saved, ok := cached[item.ID]; ok {
				saved.Source = source
				saved.Kept, saved.KeptLink, saved.fallback = "", "", false
				if item.Title != "" {
					saved.Title = item.Title
				}
				if item.Number != "" {
					saved.Number = item.Number
				}
				if item.ReleaseDate != "" {
					saved.ReleaseDate = item.ReleaseDate
				}
				if item.Score != "" {
					saved.Score = item.Score
				}
				if item.Duration != "" {
					saved.Duration = item.Duration
				}
				rows = append(rows, saved)
				resumed++
				consecutiveErrors = 0
				if progress != nil {
					progress(idx+1, total)
				}
				continue
			}
		}

		// Pace before every upstream magnet request, including the first one and
		// every retry. The list pages already consumed the window, so this keeps
		// the gap between the last page and the first magnet request honest.
		if err := s.waitPace(ctx); err != nil {
			break
		}

		var res magnetResources
		var err error
		client := s.upstream()
		for attempt := 0; attempt < 3; attempt++ {
			if attempt > 0 {
				// A retry is still an upstream request: it must observe the floor.
				if waitErr := s.waitPace(ctx); waitErr != nil {
					err = waitErr
					break
				}
			}
			res, err = s.fetchMagnetResources(ctx, client, item.ID)
			if err == nil {
				break
			}
			if s.coolIfRejected(client, err) {
				// This account is out; try the next one instead of retrying the
				// same rejected token.
				client = s.upstream()
			}
			if ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			row.Status = "error: " + err.Error()
			rows = append(rows, row)
			consecutiveErrors++
			if progress != nil {
				progress(idx+1, total)
			}
			if consecutiveErrors >= magnetErrorBudget {
				abortReason = fmt.Sprintf("连续 %d 部影片抓取失败，已停止（%v）", consecutiveErrors, err)
				s.logf("error", "磁力抓取连续失败 %d 次，任务提前停止：%v", consecutiveErrors, err)
				break
			}
			continue
		}
		consecutiveErrors = 0
		if res.Extended {
			extended++
		}

		magnets := res.Magnets
		row.MagnetCount = len(magnets)
		number := row.Number
		if best, _ := exportPickLargest(magnets, nil); best != nil {
			row.MaxTitle = exportToStr(best["name"])
			row.MaxSize = exportFormatSizeMB(exportMagnetSize(best))
			row.MaxLink = javdb.MagnetURI(best)
		}
		if sub, cnt := exportPickLargest(magnets, func(m map[string]any) bool {
			return exportIsChineseSubtitle(exportToStr(m["name"]), number, exportToBool(m["cnsub"]))
		}); sub != nil {
			row.SubCount = cnt
			row.SubTitle = exportToStr(sub["name"])
			row.SubSize = exportFormatSizeMB(exportMagnetSize(sub))
			row.SubLink = javdb.MagnetURI(sub)
		}
		if ltx, cnt := exportPickLargest(magnets, func(m map[string]any) bool {
			return exportIsLtx(exportToStr(m["name"]))
		}); ltx != nil {
			row.LtxCount = cnt
			row.LtxTitle = exportToStr(ltx["name"])
			row.LtxSize = exportFormatSizeMB(exportMagnetSize(ltx))
			row.LtxLink = javdb.MagnetURI(ltx)
		}
		if ed2k, cnt := exportPickLargest(res.Ed2k, func(m map[string]any) bool {
			return ed2kURI(m) != ""
		}); ed2k != nil {
			row.Ed2kCount = cnt
			row.Ed2kTitle = exportToStr(ed2k["name"])
			row.Ed2kSize = exportFormatSizeMB(exportMagnetSize(ed2k))
			row.Ed2kLink = ed2kURI(ed2k)
		}
		if len(magnets) == 0 && len(res.Ed2k) == 0 {
			row.Status = "ok: 无资源"
		}
		// Checkpoint immediately: a later stop (risk control, cancel, crash)
		// keeps every movie finished so far for the next resume.
		if s.magnetIndex != nil && index != nil && index.Dimension != "" && index.Scope != "" {
			if recErr := s.magnetIndex.record(index.Dimension, index.Scope, index.Label, item.ID, row); recErr != nil {
				s.logf("warn", "保存断点索引失败（不影响当前抓取）：%v", recErr)
			}
		}
		rows = append(rows, row)
		if progress != nil {
			progress(idx+1, total)
		}
	}

	// The preference pass runs after the loop so a row is only labelled once all
	// its editions are known, and so an aborted run still labels what it kept.
	for i := range rows {
		s.applyMagnetPreference(&rows[i], prefer)
	}

	stats := MagnetExportStats{Total: len(rows), AbortReason: abortReason, Extended: extended, Resumed: resumed}
	for _, row := range rows {
		if row.SubCount > 0 {
			stats.WithSub++
		}
		if row.LtxCount > 0 {
			stats.WithLtx++
		}
		if row.Ed2kCount > 0 {
			stats.WithEd2k++
		}
		if row.fallback {
			stats.Fallback++
		}
		if row.Status == "ok" || row.Status == "ok: 无资源" {
			stats.Success++
		} else if strings.HasPrefix(row.Status, "error") {
			stats.Errors++
		}
	}
	return rows, stats
}

// applyMagnetPreference records which edition this run keeps. When the requested
// edition is missing the main magnet is kept instead and labelled, so a row never
// claims an edition it does not have.
func (s *Server) applyMagnetPreference(row *magnetExportRow, prefer string) {
	switch prefer {
	case preferCnsub:
		row.Kept, row.KeptLink = "中字", row.SubLink
	case preferLtx:
		row.Kept, row.KeptLink = "LTX", row.LtxLink
	case preferEd2k:
		row.Kept, row.KeptLink = "ED2K", row.Ed2kLink
	case preferAll:
		row.Kept = "全部"
		return
	default:
		row.Kept, row.KeptLink = "主磁力", row.MaxLink
	}
	if row.KeptLink != "" {
		return
	}
	row.fallback = true
	row.Kept, row.KeptLink = "主磁力", row.MaxLink
	switch {
	case row.MaxLink == "":
		row.Kept = "无磁力"
	case prefer == preferCnsub:
		row.Kept = "主磁力(无中字)"
	case prefer == preferLtx:
		row.Kept = "主磁力(无LTX)"
	case prefer == preferEd2k:
		row.Kept = "主磁力(无ED2K)"
	}
}

// handleMagnetsExport fetches magnets for each supplied movie and applies the
// classification rules (largest / Chinese subtitle / LTX).
func (s *Server) handleMagnetsExport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Movies  []map[string]any `json:"movies"`
		DelayMs int              `json:"delay_ms"`
		// Prefer selects which edition to keep: max|cnsub|ltx|all.
		Prefer string `json:"prefer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if len(req.Movies) == 0 {
		writeError(w, http.StatusBadRequest, "movies is required")
		return
	}
	delayMin, delayMax := resolveDelayRange(map[string]string{
		"delay_min_ms": strconv.Itoa(req.DelayMs),
		"delay_max_ms": strconv.Itoa(req.DelayMs),
	})
	// Serialize with background tasks so the safe pacing is never doubled up by
	// two concurrent crawls.
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	items := make([]crawlItem, 0, len(req.Movies))
	for _, m := range req.Movies {
		items = append(items, crawlItemFromMovie(m))
	}
	rows, stats := s.runMagnetsExport(r.Context(), items, req.Prefer, "手动导出", delayMin, delayMax, nil, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"rows":      rows,
		"total":     stats.Total,
		"with_sub":  stats.WithSub,
		"with_ltx":  stats.WithLtx,
		"with_ed2k": stats.WithEd2k,
		"success":   stats.Success,
		"errors":    stats.Errors,
		"extended":  stats.Extended,
		"fallback":  stats.Fallback,
		"resumed":   stats.Resumed,
		"prefer":    exportNormalizePrefer(req.Prefer),
	})
}
