package web

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/nu1lkali/javdb-web/internal/session"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

// crawlParam describes one input a dimension needs. The UI renders the form
// from these declarations, so adding a dimension never requires a second
// hand-written form on the client.
type crawlParam struct {
	Key         string       `json:"key"`
	Label       string       `json:"label"`
	Placeholder string       `json:"placeholder,omitempty"`
	Required    bool         `json:"required,omitempty"`
	Options     []crawlValue `json:"options,omitempty"`
}

// crawlValue is one selectable value for a parameter.
type crawlValue struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// crawlDimension is one data entry point that yields a paginated list of
// movies (or, for a few kinds, entities). Collection, dedupe, incremental
// filtering and export all work off this description, so a new dimension is
// declared here and immediately usable by the task API and the UI.
type crawlDimension struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
	Unit string `json:"unit"`
	// Single marks a dimension whose upstream returns the whole set in one
	// response, so paging would only repeat it.
	Single bool `json:"single"`
	// Personal marks a dimension that reads the signed-in account's own library.
	// Those reads must not be spread over the account pool: the result belongs to
	// one account.
	Personal bool `json:"personal"`
	// MaxPages caps pagination for this dimension. Zero means the global default.
	MaxPages int          `json:"max_pages"`
	Params   []crawlParam `json:"params"`
	// ScopeKeys lists the params that define "the same result set" for
	// incremental collection. A list id belongs in the scope; a page number or a
	// delay does not.
	ScopeKeys []string `json:"-"`
	// Fetch reads one page. limit is a page-size hint; upstream may cap it.
	// It carries no JSON tag because it is a function: the client only ever sees
	// the declarative fields, never the reader.
	Fetch func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) `json:"-"`
}

// crawlZoneOptions / crawlPeriodOptions keep the declared forms and the
// server-side validation from drifting apart.
var crawlZoneOptions = []crawlValue{
	{Value: "censored", Label: "有码"},
	{Value: "uncensored", Label: "无码"},
	{Value: "western", Label: "欧美"},
	{Value: "fc2", Label: "FC2"},
}

var crawlPeriodOptions = []crawlValue{
	{Value: "day", Label: "日"},
	{Value: "week", Label: "周"},
	{Value: "month", Label: "月"},
	{Value: "year", Label: "年"},
}

var crawlSortOptions = []crawlValue{
	{Value: "update", Label: "最近更新"},
	{Value: "release", Label: "发行日期"},
	{Value: "score", Label: "评分"},
	{Value: "hit", Label: "热度"},
}

// crawlDimensions is the ordered registry. Order is the order the UI shows.
var crawlDimensions = []crawlDimension{
	{
		ID: "list", Name: "清单", Note: "按清单 ID 收录全部影片", Unit: "部",
		MaxPages: 500, ScopeKeys: []string{"id"},
		Params: []crawlParam{
			{Key: "id", Label: "清单 ID 或链接", Placeholder: "例如 abc123 或 https://javdb.com/lists/abc123", Required: true},
			{Key: "sort", Label: "排序", Options: crawlSortOptions},
		},
		Fetch: fetchEntityMovies("list"),
	},
	{
		ID: "actor", Name: "演员影片", Note: "收录某位演员的全部作品", Unit: "部",
		MaxPages: 500, ScopeKeys: []string{"id"},
		Params: []crawlParam{
			{Key: "id", Label: "演员 ID 或名称", Placeholder: "可填演员 ID，也可填姓名自动解析", Required: true},
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
		},
		Fetch: fetchEntityMovies("actor"),
	},
	{
		ID: "series", Name: "系列影片", Note: "收录某个系列的全部作品", Unit: "部",
		MaxPages: 200, ScopeKeys: []string{"id"},
		Params: []crawlParam{
			{Key: "id", Label: "系列 ID 或名称", Required: true},
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
		},
		Fetch: fetchEntityMovies("series"),
	},
	{
		ID: "maker", Name: "片商影片", Note: "收录某个片商的全部作品", Unit: "部",
		MaxPages: 300, ScopeKeys: []string{"id"},
		Params: []crawlParam{
			{Key: "id", Label: "片商 ID 或名称", Required: true},
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
		},
		Fetch: fetchEntityMovies("maker"),
	},
	{
		ID: "director", Name: "导演影片", Note: "收录某个导演的全部作品", Unit: "部",
		MaxPages: 300, ScopeKeys: []string{"id"},
		Params: []crawlParam{
			{Key: "id", Label: "导演 ID 或名称", Required: true},
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
		},
		Fetch: fetchEntityMovies("director"),
	},
	{
		ID: "latest", Name: "最近更新", Note: "按更新或发行时间取全站最新影片", Unit: "部",
		MaxPages: 200, ScopeKeys: []string{"type", "filter_by", "sort_by"},
		Params: []crawlParam{
			{Key: "type", Label: "类别", Options: []crawlValue{
				{Value: "all", Label: "全部"}, {Value: "0", Label: "有码"},
				{Value: "1", Label: "无码"}, {Value: "2", Label: "欧美"},
				{Value: "3", Label: "FC2"}, {Value: "4", Label: "动漫"},
			}},
			{Key: "filter_by", Label: "筛选", Options: []crawlValue{
				{Value: "all", Label: "全部"}, {Value: "p", Label: "可播放"},
				{Value: "c", Label: "含字幕"}, {Value: "m", Label: "含磁链"},
			}},
			{Key: "sort_by", Label: "排序", Options: []crawlValue{
				{Value: "update", Label: "最近更新"}, {Value: "release", Label: "最新发行"},
			}},
		},
		Fetch: func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
			res, err := c.MoviesLatest(ctx, javdb.LatestOptions{
				Type: p["type"], FilterBy: p["filter_by"], SortBy: p["sort_by"],
				Page: page, Limit: limit,
			})
			if err != nil {
				return nil, err
			}
			return res.Movies(), nil
		},
	},
	{
		ID: "rankings", Name: "排行榜", Note: "按周期取影片或播放排行", Unit: "部",
		Single: true, ScopeKeys: []string{"kind", "type", "period"},
		Params: []crawlParam{
			{Key: "kind", Label: "类别", Options: []crawlValue{
				{Value: "movies", Label: "影片"}, {Value: "playback", Label: "播放"},
			}},
			{Key: "type", Label: "区域", Options: crawlZoneOptions},
			{Key: "period", Label: "周期", Options: crawlPeriodOptions},
		},
		Fetch: func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
			zone := p["type"]
			if zone == "" {
				zone = "censored"
			}
			period := p["period"]
			if period == "" {
				period = "week"
			}
			if p["kind"] == "playback" {
				if period == "year" {
					period = "month"
				}
				res, err := c.RankingsPlayback(ctx, zone, period)
				if err != nil {
					return nil, err
				}
				return res.Named("movies"), nil
			}
			res, err := c.RankingsMovies(ctx, zone, period)
			if err != nil {
				return nil, err
			}
			return res.Named("movies"), nil
		},
	},
	{
		ID: "top250", Name: "TOP250", Note: "按排名取 TOP250 影片", Unit: "部",
		MaxPages: 10, ScopeKeys: []string{"zone", "year"},
		Params: []crawlParam{
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
			{Key: "year", Label: "年份", Placeholder: "留空表示全部年份"},
		},
		Fetch: func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
			res, err := c.Top250(ctx, p["zone"], p["year"], 1, page, limit, false)
			if err != nil {
				return nil, err
			}
			return res.Named("movies"), nil
		},
	},
	{
		ID: "browse", Name: "标签浏览", Note: "按区域与标签筛选的全部影片", Unit: "部",
		MaxPages: 300, ScopeKeys: []string{"zone", "tag", "main", "year", "month", "sort", "order"},
		Params: []crawlParam{
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
			{Key: "tag", Label: "标签 ID", Placeholder: "逗号分隔，可留空"},
			{Key: "main", Label: "属性", Placeholder: "例如 p(可播放) c(字幕) m(磁链)，逗号分隔"},
			{Key: "year", Label: "年份", Placeholder: "2024"},
			{Key: "month", Label: "月份", Placeholder: "01"},
			{Key: "sort", Label: "排序", Options: crawlSortOptions},
		},
		Fetch: func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
			opt := javdb.BrowseOptions{
				Page: page, Limit: limit, Zone: p["zone"], Year: p["year"],
				Month: p["month"], Sort: p["sort"], Order: p["order"],
			}
			if v := p["tag"]; v != "" {
				opt.TagIDs = splitList(v)
			}
			if v := p["main"]; v != "" {
				opt.Main = splitList(v)
			}
			res, err := c.Browse(ctx, opt)
			if err != nil {
				return nil, err
			}
			return res.Movies(), nil
		},
	},
	{
		ID: "search", Name: "关键词搜索", Note: "按关键词搜索影片", Unit: "部",
		MaxPages: 100, ScopeKeys: []string{"q", "zone", "sort", "filter_by", "type"},
		Params: []crawlParam{
			{Key: "q", Label: "关键词", Placeholder: "影片名、番号或演员名", Required: true},
			{Key: "zone", Label: "区域", Options: crawlZoneOptions},
			{Key: "sort", Label: "排序", Options: crawlSortOptions},
			{Key: "filter_by", Label: "筛选", Options: []crawlValue{
				{Value: "", Label: "无"}, {Value: "can_play", Label: "可播放"},
				{Value: "magnets", Label: "含磁链"}, {Value: "subtitle", Label: "含字幕"},
			}},
		},
		Fetch: func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
			res, err := c.Search(ctx, p["q"], javdb.SearchOptions{
				Page: page, Limit: limit, Zone: p["zone"], Sort: p["sort"],
				FilterBy: p["filter_by"], Type: "movie",
			})
			if err != nil {
				return nil, err
			}
			return res.Movies(), nil
		},
	},
	{
		ID: "library", Name: "我的资料库", Note: "已看、想看、最近浏览或收藏", Unit: "部",
		Single: true, Personal: true, ScopeKeys: []string{"kind", "collect"},
		Params: []crawlParam{
			{Key: "kind", Label: "类别", Options: []crawlValue{
				{Value: "watched", Label: "已看"}, {Value: "want", Label: "想看"},
				{Value: "recent", Label: "最近浏览"}, {Value: "collect", Label: "收藏"},
			}},
			{Key: "collect", Label: "收藏类型", Options: []crawlValue{
				{Value: "actors", Label: "演员"}, {Value: "series", Label: "系列"},
				{Value: "codes", Label: "番号"}, {Value: "makers", Label: "片商"},
				{Value: "directors", Label: "导演"},
			}},
		},
		Fetch: func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
			// Library reads always use the primary client: the data belongs to
			// the selected account, not to whichever account is up next.
			switch p["kind"] {
			case "want":
				return s.client.WantMovies(ctx)
			case "recent":
				return s.client.RecentViewed(ctx)
			case "collect":
				kind := p["collect"]
				if kind == "" {
					kind = "actors"
				}
				return s.client.Collected(ctx, kind)
			default:
				return s.client.WatchedMovies(ctx)
			}
		},
	},
}

// fetchEntityMovies builds the reader shared by every "entity → movies"
// dimension. prepareCrawlParams resolves the name/id once per run and stores it
// as resolved_id, so paging does not spend an extra request on every page.
func fetchEntityMovies(kind string) func(*Server, context.Context, *session.Client, map[string]string, int, int) ([]map[string]any, error) {
	return func(s *Server, ctx context.Context, c *session.Client, p map[string]string, page, limit int) ([]map[string]any, error) {
		id := strings.TrimSpace(p["resolved_id"])
		if id == "" {
			ref := strings.TrimSpace(p["id"])
			if ref == "" {
				return nil, fmt.Errorf("缺少目标 ID")
			}
			resolved, err := c.ResolveEntity(ctx, kind, ref, p["zone"])
			if err != nil {
				return nil, err
			}
			id = resolved
		}
		res, err := c.EntityMovies(ctx, kind, id, javdb.EntityMoviesOptions{
			Zone: p["zone"], Page: page, Limit: limit, Sort: p["sort"], Order: p["order"],
		})
		if err != nil {
			return nil, err
		}
		return res.Movies(), nil
	}
}

// crawlDimensionByID resolves a registry entry. An empty id falls back to the
// list dimension, which is what the original single-source export used.
func crawlDimensionByID(id string) (crawlDimension, bool) {
	if id == "" {
		id = "list"
	}
	for _, d := range crawlDimensions {
		if d.ID == id {
			return d, true
		}
	}
	return crawlDimension{}, false
}

// crawlScopeString builds the stable incremental key from the declared scope
// params. Values are sorted, so an equivalent request built in a different order
// resolves to the same scope.
func crawlScopeString(d crawlDimension, p map[string]string) string {
	parts := make([]string, 0, len(d.ScopeKeys))
	for _, k := range d.ScopeKeys {
		v := strings.TrimSpace(p[k])
		if v == "" {
			continue
		}
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, "&")
}

// crawlLabel is the human-readable scope label used in the UI and in the
// incremental state file.
func crawlLabel(d crawlDimension, p map[string]string) string {
	for _, k := range []string{"title", "q", "id", "collect", "kind"} {
		if v := strings.TrimSpace(p[k]); v != "" {
			return v
		}
	}
	return d.Name
}

// validateCrawlParams rejects a request that cannot produce a result instead of
// letting it reach the upstream and fail with a confusing message.
func validateCrawlParams(d crawlDimension, p map[string]string) error {
	for _, param := range d.Params {
		if !param.Required {
			continue
		}
		if strings.TrimSpace(p[param.Key]) == "" {
			return fmt.Errorf("「%s」需要填写%s", d.Name, param.Label)
		}
	}
	return nil
}

// crawlDimensionViews is the client-facing registry. Fetch is dropped because a
// function is not serializable; params stay so the form is data-driven.
func crawlDimensionViews() []crawlDimension {
	out := make([]crawlDimension, 0, len(crawlDimensions))
	for _, d := range crawlDimensions {
		d.Fetch = nil
		out = append(out, d)
	}
	return out
}

func splitList(v string) []string {
	fields := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' || r == ' ' })
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// parseIntDefault keeps call sites free of repeated strconv error handling.
func parseIntDefault(raw string, def int) int {
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return v
}
