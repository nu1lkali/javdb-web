// Package feed 提供信息流维度的 App API capability：最近更新、随机推荐与热门短评。
//
// 这些接口各自独立，互不依赖 browse 的标签掩码，因此单独成包：
//   - 最近更新按发行时间与更新排序，用于「最新上架 / 最近更新」；
//   - 随机推荐一次返回一批影片，用于「手气不错」；
//   - 热门短评按周期返回评论，用于「热门短评」。
package feed

import (
	"encoding/json"
	"strconv"

	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/client"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/model"
)

// FeedEndpoint 提供信息流读取 capability。
type FeedEndpoint struct {
	c *client.Client
}

// NewFeed 用共享 transport 构造 feed capability。
func NewFeed(c *client.Client) *FeedEndpoint {
	return &FeedEndpoint{c: c}
}

// LatestOptions 描述最近更新的一次单页读取。
//
// Type 直接透传上游的类别取值（all / 0 / 1 / 2 / 3 / 4），FilterBy 与 SortBy
// 同理；调用方负责给出合法值，服务端只补齐空值与分页默认值。
type LatestOptions struct {
	Type     string
	FilterBy string
	SortBy   string
	Page     int
	Limit    int
}

// Latest 读取 GET /api/v1/movies/latest。
func (e *FeedEndpoint) Latest(opt LatestOptions) (model.SearchResult, error) {
	if opt.Type == "" {
		opt.Type = "all"
	}
	if opt.FilterBy == "" {
		opt.FilterBy = "all"
	}
	if opt.SortBy == "" {
		opt.SortBy = "update"
	}
	if opt.Page <= 0 {
		opt.Page = 1
	}
	if opt.Limit <= 0 {
		opt.Limit = 20
	}
	params := map[string]string{
		"type":      opt.Type,
		"filter_by": opt.FilterBy,
		"sort_by":   opt.SortBy,
		"page":      strconv.Itoa(opt.Page),
		"limit":     strconv.Itoa(opt.Limit),
	}
	var data map[string]json.RawMessage
	if err := e.c.GetJSON("/api/v1/movies/latest", params, &data); err != nil {
		return nil, err
	}
	return model.SearchResult(data), nil
}

// Lucky 读取 GET /api/v1/movies/lucky，一次返回一批随机影片。
func (e *FeedEndpoint) Lucky() (model.SearchResult, error) {
	var data map[string]json.RawMessage
	if err := e.c.GetJSON("/api/v1/movies/lucky", nil, &data); err != nil {
		return nil, err
	}
	return model.SearchResult(data), nil
}

// HotReviews 读取 GET /api/v1/reviews/hotly。
// period 为空时按最新处理；返回的原始 payload 交由调用方按需解码，
// 因为不同周期的字段并不完全一致。
func (e *FeedEndpoint) HotReviews(period string, page, limit int) (map[string]json.RawMessage, error) {
	if period == "" {
		period = "latest"
	}
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 24
	}
	params := map[string]string{
		"period": period,
		"page":   strconv.Itoa(page),
		"limit":  strconv.Itoa(limit),
	}
	var data map[string]json.RawMessage
	if err := e.c.GetJSON("/api/v1/reviews/hotly", params, &data); err != nil {
		return nil, err
	}
	return data, nil
}
