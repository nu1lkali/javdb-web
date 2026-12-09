// Package catalog 汇总「目录类」只读接口：演员、系列、片商、导演、发行商、
// 资讯、往期佳片、短评发现、磁链搜索与高级搜索。
//
// 这些接口共同的特征是「按条目浏览」而不是「按影片检索」，与 browse 的标签掩码
// 无关，因此单独成包，避免把筛选逻辑混进影片检索路径。
package catalog

import (
	"strconv"
	"strings"

	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/client"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/model"
)

// CatalogEndpoint 提供目录类读取 capability。
type CatalogEndpoint struct {
	c *client.Client
}

// NewCatalog 用共享 transport 构造 catalog capability。
func NewCatalog(c *client.Client) *CatalogEndpoint {
	return &CatalogEndpoint{c: c}
}

func paging(page, limit, defLimit int) (string, string) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = defLimit
	}
	return strconv.Itoa(page), strconv.Itoa(limit)
}

// ActorsOptions 描述演员列表的一次读取。Type/Gender 直接透传上游取值：
// Type 0 有码、1 无码、2 欧美、3 FC2、4 动漫；Gender 0 女、1 男、all 不限。
// 其余字段是身体条件区间，格式为 "最小,最大"，留空表示不限。
type ActorsOptions struct {
	Type   string
	Gender string
	Age    string
	Height string
	Cup    string
	Bust   string
	Waist  string
	Hips   string
	SortBy string
	Page   int
	Limit  int
}

// ActorsPage 读取 GET /api/v1/actors。
func (e *CatalogEndpoint) ActorsPage(opt ActorsOptions) (model.SearchResult, error) {
	if opt.Type == "" {
		opt.Type = "0"
	}
	if opt.Gender == "" {
		opt.Gender = "all"
	}
	page, limit := paging(opt.Page, opt.Limit, 30)
	params := map[string]string{
		"type":   opt.Type,
		"gender": opt.Gender,
		"page":   page,
		"limit":  limit,
	}
	for k, v := range map[string]string{
		"age": opt.Age, "height": opt.Height, "cup": opt.Cup,
		"bust": opt.Bust, "waist": opt.Waist, "hips": opt.Hips,
		"sort_by": opt.SortBy,
	} {
		if strings.TrimSpace(v) != "" {
			params[k] = v
		}
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/actors", params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ActorsRecommend 读取 GET /api/v1/actors/recommend，即演员推荐位。
func (e *CatalogEndpoint) ActorsRecommend() (model.SearchResult, error) {
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/actors/recommend", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SeriesLetters 读取 GET /api/v1/series/letters，即系列首字母索引。
func (e *CatalogEndpoint) SeriesLetters(page, limit int) (model.SearchResult, error) {
	p, l := paging(page, limit, 24)
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/series/letters", map[string]string{"page": p, "limit": l}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SeriesPage 读取 GET /api/v1/series。
func (e *CatalogEndpoint) SeriesPage(typ string, page, limit int) (model.SearchResult, error) {
	if typ == "" {
		typ = "0"
	}
	p, l := paging(page, limit, 24)
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/series", map[string]string{"type": typ, "page": p, "limit": l}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// MakersPage 读取 GET /api/v1/makers。
func (e *CatalogEndpoint) MakersPage(typ string, page, limit int) (model.SearchResult, error) {
	if typ == "" {
		typ = "0"
	}
	p, l := paging(page, limit, 24)
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/makers", map[string]string{"type": typ, "page": p, "limit": l}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// DirectorsPage 读取 GET /api/v1/directors。
func (e *CatalogEndpoint) DirectorsPage(typ string, page, limit int) (model.SearchResult, error) {
	if typ == "" {
		typ = "0"
	}
	p, l := paging(page, limit, 24)
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/directors", map[string]string{"type": typ, "page": p, "limit": l}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PublisherInfo 读取 GET /api/v1/publishers/{id}。
func (e *CatalogEndpoint) PublisherInfo(id string) (map[string]any, error) {
	var out map[string]any
	if err := e.c.GetJSON("/api/v1/publishers/"+id, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PublisherMovies 读取发行商名下的影片。上游没有独立的发行商影片路径，而是复用
// /api/v1/movies/tags 的 filter_by，格式为 "类型:p:发行商ID:过滤条件"。
func (e *CatalogEndpoint) PublisherMovies(id, typ, filter, sortBy, orderBy string, page, limit int) (model.SearchResult, error) {
	if typ == "" {
		typ = "0"
	}
	if sortBy == "" {
		sortBy = "release"
	}
	if orderBy == "" {
		orderBy = "desc"
	}
	p, l := paging(page, limit, 24)
	params := map[string]string{
		"filter_by": typ + ":p:" + id + ":" + filter,
		"sort_by":   sortBy,
		"order_by":  orderBy,
		"page":      p,
		"limit":     l,
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/movies/tags", params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Articles 读取 GET /api/v1/articles，即资讯列表。
func (e *CatalogEndpoint) Articles(authorID, categoryID string, page, limit int) (model.SearchResult, error) {
	p, l := paging(page, limit, 12)
	params := map[string]string{"page": p, "limit": l}
	if authorID != "" {
		params["author_id"] = authorID
	}
	if categoryID != "" {
		params["category_id"] = categoryID
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/articles", params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ArticleDetail 读取 GET /api/v1/articles/{id}。
func (e *CatalogEndpoint) ArticleDetail(id string) (map[string]any, error) {
	var out map[string]any
	if err := e.c.GetJSON("/api/v1/articles/"+id, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RecommendPeriods 读取 GET /api/v1/movies/recommend_periods，即往期佳片期数。
func (e *CatalogEndpoint) RecommendPeriods(page, limit int) (model.SearchResult, error) {
	p, l := paging(page, limit, 24)
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/movies/recommend_periods", map[string]string{"page": p, "limit": l}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RecommendPeriodMovies 读取 GET /api/v1/movies/recommend，即某一期的佳片。
func (e *CatalogEndpoint) RecommendPeriodMovies(period int) (model.SearchResult, error) {
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/movies/recommend", map[string]string{"period": strconv.Itoa(period)}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReviewsDiscover 读取 GET /api/v1/reviews/discover，即短评随机发现流。
func (e *CatalogEndpoint) ReviewsDiscover() (model.SearchResult, error) {
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/reviews/discover", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReviewsRanking 读取 GET /api/v1/reviews/ranking，period ∈ weekly|monthly。
func (e *CatalogEndpoint) ReviewsRanking(period string, page int) (model.SearchResult, error) {
	if period == "" {
		period = "weekly"
	}
	if page <= 0 {
		page = 1
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/reviews/ranking", map[string]string{
		"period": period, "page": strconv.Itoa(page),
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SearchMagnet 读取 GET /api/v1/search_magnet，即按磁链关键词检索。
// sortBy ∈ relevance|created|files|size。
func (e *CatalogEndpoint) SearchMagnet(q, sortBy string, page, limit int) (model.SearchResult, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return model.SearchResult{}, nil
	}
	if sortBy == "" {
		sortBy = "relevance"
	}
	p, l := paging(page, limit, 24)
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/search_magnet", map[string]string{
		"q": q, "sort_by": sortBy, "from_recent": "true", "page": p, "limit": l,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AdvancedSearch 读取 GET /api/v1/advanced_search。参数由调用方组装，服务端只负责
// 透传：字段较多且互相独立，集中在这里白名单会随着上游调整而失配。
func (e *CatalogEndpoint) AdvancedSearch(params map[string]string) (model.SearchResult, error) {
	if params == nil {
		params = map[string]string{}
	}
	if params["page"] == "" {
		params["page"] = "1"
	}
	if params["limit"] == "" {
		params["limit"] = "24"
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/advanced_search", params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AdvancedSuggestions 读取 GET /api/v1/advanced_search/suggestions。
// kind ∈ actor|maker|series|director|publisher。
func (e *CatalogEndpoint) AdvancedSuggestions(kind, q, typ string) (model.SearchResult, error) {
	switch kind {
	case "actor", "maker", "series", "director", "publisher":
	default:
		return nil, nil
	}
	if strings.TrimSpace(q) == "" {
		return model.SearchResult{}, nil
	}
	if typ == "" {
		typ = "0"
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/advanced_search/suggestions", map[string]string{
		"kind": kind, "q": q, "type": typ,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// UserProfile 读取 GET /api/v1/users，即当前账号资料。
func (e *CatalogEndpoint) UserProfile() (map[string]any, error) {
	var out map[string]any
	if err := e.c.GetJSON("/api/v1/users", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// UserAdditionalInfo 读取 GET /api/v1/users/additional，即账号附加统计。
func (e *CatalogEndpoint) UserAdditionalInfo() (map[string]any, error) {
	var out map[string]any
	if err := e.c.GetJSON("/api/v1/users/additional", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}
