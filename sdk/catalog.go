package javdb

import (
	"context"

	"github.com/nu1lkali/javdb-web/internal/javdb/appapi"
)

// ActorsOptions 是演员列表读取参数。Type 0 有码、1 无码、2 欧美、3 FC2、4 动漫；
// Gender 0 女、1 男、all 不限；Age/Height/Cup/Bust/Waist/Hips 为 "最小,最大" 区间。
type ActorsOptions = appapi.ActorsOptions

// ActorsPage 读取演员列表（GET /api/v1/actors）。
func (c *Client) ActorsPage(ctx context.Context, opt ActorsOptions) (SearchResult, error) {
	_ = ctx
	return c.api.ActorsPage(opt)
}

// ActorsRecommend 读取演员推荐位（GET /api/v1/actors/recommend）。
func (c *Client) ActorsRecommend(ctx context.Context) (SearchResult, error) {
	_ = ctx
	return c.api.ActorsRecommend()
}

// SeriesLetters 读取系列首字母索引（GET /api/v1/series/letters）。
func (c *Client) SeriesLetters(ctx context.Context, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.SeriesLetters(page, limit)
}

// SeriesPage 读取系列列表（GET /api/v1/series）。
func (c *Client) SeriesPage(ctx context.Context, typ string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.SeriesPage(typ, page, limit)
}

// MakersPage 读取片商列表（GET /api/v1/makers）。
func (c *Client) MakersPage(ctx context.Context, typ string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.MakersPage(typ, page, limit)
}

// DirectorsPage 读取导演列表（GET /api/v1/directors）。
func (c *Client) DirectorsPage(ctx context.Context, typ string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.DirectorsPage(typ, page, limit)
}

// PublisherInfo 读取发行商资料（GET /api/v1/publishers/{id}）。
func (c *Client) PublisherInfo(ctx context.Context, id string) (map[string]any, error) {
	_ = ctx
	return c.api.PublisherInfo(id)
}

// PublisherMovies 读取发行商名下影片。上游复用 /api/v1/movies/tags 的 filter_by，
// 由本方法负责拼出 "类型:p:发行商ID:过滤条件"。
func (c *Client) PublisherMovies(ctx context.Context, id, typ, filter, sortBy, orderBy string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.PublisherMovies(id, typ, filter, sortBy, orderBy, page, limit)
}

// Articles 读取资讯列表（GET /api/v1/articles）。
func (c *Client) Articles(ctx context.Context, authorID, categoryID string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.Articles(authorID, categoryID, page, limit)
}

// ArticleDetail 读取单篇资讯（GET /api/v1/articles/{id}）。
func (c *Client) ArticleDetail(ctx context.Context, id string) (map[string]any, error) {
	_ = ctx
	return c.api.ArticleDetail(id)
}

// RecommendPeriods 读取往期佳片期数（GET /api/v1/movies/recommend_periods）。
func (c *Client) RecommendPeriods(ctx context.Context, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.RecommendPeriods(page, limit)
}

// RecommendPeriodMovies 读取某一期的佳片（GET /api/v1/movies/recommend）。
func (c *Client) RecommendPeriodMovies(ctx context.Context, period int) (SearchResult, error) {
	_ = ctx
	return c.api.RecommendPeriodMovies(period)
}

// ReviewsDiscover 读取短评发现流（GET /api/v1/reviews/discover）。
func (c *Client) ReviewsDiscover(ctx context.Context) (SearchResult, error) {
	_ = ctx
	return c.api.ReviewsDiscover()
}

// ReviewsRanking 读取短评周榜/月榜（GET /api/v1/reviews/ranking）。
func (c *Client) ReviewsRanking(ctx context.Context, period string, page int) (SearchResult, error) {
	_ = ctx
	return c.api.ReviewsRanking(period, page)
}

// SearchMagnet 按磁链关键词检索（GET /api/v1/search_magnet）。
func (c *Client) SearchMagnet(ctx context.Context, q, sortBy string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.SearchMagnet(q, sortBy, page, limit)
}

// AdvancedSearch 执行高级搜索（GET /api/v1/advanced_search）。参数原样透传。
func (c *Client) AdvancedSearch(ctx context.Context, params map[string]string) (SearchResult, error) {
	_ = ctx
	return c.api.AdvancedSearch(params)
}

// AdvancedSuggestions 读取高级搜索的实体建议（GET /api/v1/advanced_search/suggestions）。
func (c *Client) AdvancedSuggestions(ctx context.Context, kind, q, typ string) (SearchResult, error) {
	_ = ctx
	return c.api.AdvancedSuggestions(kind, q, typ)
}

// UserInfo 读取当前账号资料（GET /api/v1/users）。
func (c *Client) UserInfo(ctx context.Context) (map[string]any, error) {
	_ = ctx
	return c.api.UserProfile()
}

// UserAdditional 读取当前账号附加统计（GET /api/v1/users/additional）。
func (c *Client) UserAdditional(ctx context.Context) (map[string]any, error) {
	_ = ctx
	return c.api.UserAdditionalInfo()
}
