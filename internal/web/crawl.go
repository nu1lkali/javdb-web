package web

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nu1lkali/javdb-web/internal/session"
)

// crawlPageSize is the page size used when walking a whole dimension. It is
// larger than the UI page size to reduce round trips; upstream may still cap it.
const crawlPageSize = 100

// crawlDefaultMaxPages is the hard safety cap for dimensions that do not declare
// their own limit. A broken upstream that repeats the same page forever must not
// keep a task alive.
const crawlDefaultMaxPages = 500

// crawlStalePages is how many consecutive pages without a single new item count
// as "the end". Some endpoints repeat the last page instead of returning an
// empty one, so one stale page alone is not conclusive.
const crawlStalePages = 2

// crawlItem is the normalized shape of one collected record. Every dimension
// reduces to this, so export columns, de-duplication and incremental state do not
// each need to know which endpoint produced the row.
type crawlItem struct {
	ID           string         `json:"id"`
	Number       string         `json:"number"`
	Title        string         `json:"title"`
	ReleaseDate  string         `json:"release_date"`
	Score        string         `json:"score"`
	Duration     string         `json:"duration"`
	Cover        string         `json:"cover"`
	MagnetsCount int            `json:"magnets_count"`
	Raw          map[string]any `json:"-"`
}

// crawlItemFromMovie normalizes one upstream movie map. Title prefers the
// translated title and falls back to the original, because the UI shows both.
func crawlItemFromMovie(m map[string]any) crawlItem {
	title := exportToStr(m["title"])
	if title == "" {
		title = exportToStr(m["origin_title"])
	}
	return crawlItem{
		ID:           exportToStr(m["id"]),
		Number:       exportToStr(m["number"]),
		Title:        title,
		ReleaseDate:  strings.TrimSpace(exportToStr(m["release_date"])),
		Score:        exportToStr(m["score"]),
		Duration:     exportToStr(m["duration"]),
		Cover:        exportToStr(m["cover_url"]),
		MagnetsCount: int(exportMagnetSize(map[string]any{"size": m["magnets_count"]})),
		Raw:          m,
	}
}

// crawlOptions controls one collection run.
type crawlOptions struct {
	PageSize    int
	MaxPages    int
	DelayMin    time.Duration
	DelayMax    time.Duration
	Incremental bool
	// Progress is called after each page with the running totals. It must not
	// block: the collector calls it on the same goroutine that talks upstream.
	Progress func(pages, fetched, kept int)
}

// crawlResult is the outcome of one collection run.
type crawlResult struct {
	Items      []crawlItem `json:"-"`
	Dimension  string      `json:"dimension"`
	Scope      string      `json:"scope"`
	Label      string      `json:"label"`
	Pages      int         `json:"pages"`
	Fetched    int         `json:"fetched"`
	Duplicates int         `json:"duplicates"`
	Skipped    int         `json:"skipped"`
	// Stopped explains why paging ended, so a short result is not mistaken for
	// a failed one.
	Stopped string `json:"stopped"`
}

// crawlCollect walks one dimension page by page.
//
// The contract: either a complete set is returned, or an error. A partial set is
// never returned as if it were whole, because the export would silently claim
// movies it never saw.
func (s *Server) crawlCollect(ctx context.Context, d crawlDimension, p map[string]string, opt crawlOptions) (*crawlResult, error) {
	if opt.PageSize <= 0 {
		opt.PageSize = crawlPageSize
	}
	// Install the window this run starts with. Every wait afterwards re-reads
	// the live value, so changing it from the UI reaches this run too.
	if opt.DelayMin > 0 {
		s.setPace(opt.DelayMin, opt.DelayMax)
	}
	maxPages := d.MaxPages
	if maxPages <= 0 {
		maxPages = crawlDefaultMaxPages
	}
	// A caller-supplied cap is an instruction ("only look this far"), while the
	// built-in cap is a safety net. Reaching the former ends the run normally;
	// reaching the latter means the result is incomplete and must be an error.
	callerCap := false
	if opt.MaxPages > 0 && opt.MaxPages < maxPages {
		maxPages = opt.MaxPages
		callerCap = true
	}
	scope := crawlScopeString(d, p)
	res := &crawlResult{Dimension: d.ID, Scope: scope, Label: crawlLabel(d, p)}
	var seen map[string]bool
	if opt.Incremental {
		seen = s.crawlState.seen(d.ID, scope)
	}
	runSeen := map[string]bool{}
	stalePages := 0

	for page := 1; page <= maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if page > 1 {
			// Pace like a human flipping pages. Single-page dimensions never get
			// here, so a one-shot read stays instant.
			if err := s.waitPace(ctx); err != nil {
				return nil, err
			}
		}
		raw, err := s.crawlFetchPage(ctx, d, p, page, opt)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if page == 1 {
				return nil, err
			}
			return nil, fmt.Errorf("第 %d 页获取失败（已收集 %d 条）：%w", page, len(res.Items), err)
		}
		res.Pages++
		res.Fetched += len(raw)
		if len(raw) == 0 {
			res.Stopped = "上游返回空页"
			return res, nil
		}
		newCount := 0
		for _, m := range raw {
			it := crawlItemFromMovie(m)
			key := it.ID
			if key == "" {
				key = it.Number
			}
			if key == "" {
				key = it.Title
			}
			// A record with no identity at all cannot be de-duplicated or
			// resumed, so it is counted and dropped instead of exported blindly.
			if key == "" {
				res.Duplicates++
				continue
			}
			if runSeen[key] {
				res.Duplicates++
				continue
			}
			runSeen[key] = true
			if seen != nil && seen[it.ID] && it.ID != "" {
				res.Skipped++
				continue
			}
			res.Items = append(res.Items, it)
			newCount++
		}
		if opt.Progress != nil {
			opt.Progress(res.Pages, res.Fetched, len(res.Items))
		}
		if d.Single {
			res.Stopped = "该维度一次返回全部结果"
			return res, nil
		}
		if newCount == 0 {
			// Some endpoints repeat their last page; a second stale page in a row
			// is the point where continuing is certain to be pointless.
			stalePages++
			if stalePages >= crawlStalePages {
				res.Stopped = "连续多页无新增"
				return res, nil
			}
			continue
		}
		stalePages = 0
	}
	if callerCap {
		res.Stopped = fmt.Sprintf("已按设置的页数上限 %d 页停止", maxPages)
		return res, nil
	}
	return nil, fmt.Errorf("已达到页数上限 %d，结果可能不完整，请缩小范围后重试", maxPages)
}

// crawlFetchPage reads one page, retrying on another account when the token was
// rejected. Transport errors are retried once: they are usually transient, while
// an auth rejection is not.
func (s *Server) crawlFetchPage(ctx context.Context, d crawlDimension, p map[string]string, page int, opt crawlOptions) ([]map[string]any, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := s.waitPace(ctx); err != nil {
				return nil, err
			}
		}
		client := s.client
		if !d.Personal {
			client = s.upstream()
		}
		items, err := d.Fetch(s, ctx, client, p, page, opt.PageSize)
		if err == nil {
			return items, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !s.coolIfRejected(client, err) && !isTransientUpstreamError(err) {
			return nil, err
		}
	}
	return nil, lastErr
}

// isTransientUpstreamError reports whether a retry could plausibly help. Only
// timeouts, connection resets and 5xx responses qualify; a bad request does not.
func isTransientUpstreamError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"timeout", "timed out", "connection reset", "eof", "502", "503", "504", "temporar"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// prepareCrawlParams normalizes a request once per run: entity refs resolve to an
// id, and empty values collapse to the documented defaults. Doing it here keeps
// the page reader free of one-off requests and keeps the incremental scope stable
// across runs (a name and its id produce the same scope).
func (s *Server) prepareCrawlParams(ctx context.Context, d crawlDimension, p map[string]string) error {
	if err := validateCrawlParams(d, p); err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("缺少采集参数")
	}
	switch d.ID {
	case "list", "actor", "series", "maker", "director":
		ref := strings.TrimSpace(p["id"])
		id, err := upstreamRead(s, ctx, func(c *session.Client) (string, error) {
			return c.ResolveEntity(ctx, d.ID, ref, p["zone"])
		})
		if err != nil {
			return fmt.Errorf("无法解析%s「%s」：%w", d.Name, ref, err)
		}
		if id == "" {
			return fmt.Errorf("无法解析%s「%s」", d.Name, ref)
		}
		p["resolved_id"] = id
		// The scope should not change when the same entity is supplied as a name
		// one day and an id the next.
		p["id"] = id
	case "latest":
		if strings.TrimSpace(p["type"]) == "" {
			p["type"] = "all"
		}
		if strings.TrimSpace(p["filter_by"]) == "" {
			p["filter_by"] = "all"
		}
		if strings.TrimSpace(p["sort_by"]) == "" {
			p["sort_by"] = "update"
		}
	case "rankings":
		if strings.TrimSpace(p["kind"]) == "" {
			p["kind"] = "movies"
		}
		if strings.TrimSpace(p["type"]) == "" {
			p["type"] = "censored"
		}
		if strings.TrimSpace(p["period"]) == "" {
			p["period"] = "week"
		}
	case "top250":
		if strings.TrimSpace(p["zone"]) == "" {
			p["zone"] = "censored"
		}
	case "browse":
		if strings.TrimSpace(p["zone"]) == "" {
			p["zone"] = "censored"
		}
	case "library":
		if strings.TrimSpace(p["kind"]) == "" {
			p["kind"] = "watched"
		}
	}
	return nil
}

// crawlTitle builds a task title from the dimension and its scope.
func crawlTitle(d crawlDimension, p map[string]string) string {
	label := crawlLabel(d, p)
	if label == "" || label == d.Name {
		return d.Name + "采集"
	}
	return d.Name + "采集 · " + label
}

// crawlSummaryText renders the one-line result note shared by task messages.
func crawlSummaryText(res *crawlResult, extra string) string {
	parts := []string{
		fmt.Sprintf("%d 条（%d 页）", len(res.Items), res.Pages),
	}
	if res.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("跳过已采集 %d", res.Skipped))
	}
	if res.Duplicates > 0 {
		parts = append(parts, fmt.Sprintf("去重 %d", res.Duplicates))
	}
	if extra != "" {
		parts = append(parts, extra)
	}
	return strings.Join(parts, " · ")
}

// crawlIntParam reads an integer parameter with a default.
func crawlIntParam(p map[string]string, key string, def int) int {
	return parseIntDefault(p[key], def)
}

// crawlBoolParam treats only explicit truthy spellings as true.
func crawlBoolParam(p map[string]string, key string) bool {
	switch strings.ToLower(strings.TrimSpace(p[key])) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// crawlPageSizeParam lets a caller request a smaller page size, bounded so it
// cannot be used to hammer the upstream with tiny pages.
func crawlPageSizeParam(p map[string]string) int {
	v := crawlIntParam(p, "page_size", crawlPageSize)
	if v < 20 {
		return 20
	}
	if v > 200 {
		return 200
	}
	return v
}

// crawlMaxPagesParam bounds a caller-supplied page cap.
func crawlMaxPagesParam(p map[string]string) int {
	v := crawlIntParam(p, "max_pages", 0)
	if v < 0 {
		return 0
	}
	if v > crawlDefaultMaxPages {
		return crawlDefaultMaxPages
	}
	return v
}

// crawlScopeDescription is used in logs: it names the dimension and the scope in
// one line so two runs are distinguishable in the log view.
func crawlScopeDescription(d crawlDimension, res *crawlResult) string {
	if res.Scope == "" {
		return d.Name
	}
	return d.Name + "（" + res.Scope + "）"
}

// crawlPageText is a small formatting helper for progress messages.
func crawlPageText(pages, kept int) string {
	return "已读 " + strconv.Itoa(pages) + " 页 · 收集 " + strconv.Itoa(kept) + " 条"
}
