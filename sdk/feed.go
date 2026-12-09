package javdb

import (
	"context"

	"github.com/nu1lkali/javdb-web/internal/javdb/appapi"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/codec"
)

// LatestOptions 是最近更新读取参数。Type 透传上游类别（all/0/1/2/3/4），
// FilterBy 对应筛选属性，SortBy 支持 update/release 等排序键。
type LatestOptions = appapi.LatestOptions

// MoviesLatest 读取最近更新的一页（GET /api/v1/movies/latest）。
// 与 Browse 的标签掩码不同，它按类别与更新排序取全站结果，适合「最新上架」。
func (c *Client) MoviesLatest(ctx context.Context, opt LatestOptions) (SearchResult, error) {
	_ = ctx
	return c.api.Latest(opt)
}

// MoviesLucky 读取随机推荐的一批影片（GET /api/v1/movies/lucky）。
func (c *Client) MoviesLucky(ctx context.Context) (SearchResult, error) {
	_ = ctx
	return c.api.Lucky()
}

// HotReviews 读取热门短评（GET /api/v1/reviews/hotly）。
// period 支持 latest/day/week/month/year，空值按最新处理；返回原始 payload。
func (c *Client) HotReviews(ctx context.Context, period string, page, limit int) (map[string][]map[string]any, error) {
	_ = ctx
	raw, err := c.api.HotReviews(period, page, limit)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]map[string]any, len(raw))
	for k, v := range raw {
		out[k] = codec.ObjectArray(v)
	}
	return out, nil
}

// MovieMagnetsEx 读取 v2 磁力资源（GET /api/v2/movies/{id}/magnets）。
// 除 magnets 外还返回 ed2k 等键；缺失的键映射为空切片，调用方无需判空。
func (c *Client) MovieMagnetsEx(ctx context.Context, movieID string) (map[string][]map[string]any, error) {
	_ = ctx
	raw, err := c.api.MovieMagnetsV2(movieID)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]map[string]any, len(raw))
	for k, v := range raw {
		out[k] = codec.ObjectArray(v)
	}
	return out, nil
}
