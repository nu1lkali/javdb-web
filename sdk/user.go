package javdb

import "context"

// WatchedMovies returns all watched (看過) movies.
func (c *Client) WatchedMovies(ctx context.Context) ([]map[string]any, error) {
	_ = ctx
	return c.api.WatchedMovies()
}

// WantMovies returns all want_watch (想看) movies.
func (c *Client) WantMovies(ctx context.Context) ([]map[string]any, error) {
	_ = ctx
	return c.api.WantMovies()
}

// Mark marks a movie watched or want_watch.
func (c *Client) Mark(ctx context.Context, movieID, status string, score int, content string) (map[string]any, error) {
	_ = ctx
	return c.api.Mark(movieID, status, score, content)
}

// Unmark removes the user's review mark.
func (c *Client) Unmark(ctx context.Context, movieID string) (bool, error) {
	_ = ctx
	return c.api.Unmark(movieID)
}

// Collected returns a user collection kind.
func (c *Client) Collected(ctx context.Context, kind string) ([]map[string]any, error) {
	_ = ctx
	return c.api.Collected(kind)
}

// RecentViewed returns recently viewed movies.
func (c *Client) RecentViewed(ctx context.Context) ([]map[string]any, error) {
	_ = ctx
	return c.api.RecentViewed()
}

// CollectedPage 读取一页收藏，带类型筛选并保留分页字段。
// kind ∈ actors|series|codes|makers|directors。
func (c *Client) CollectedPage(ctx context.Context, kind string, page, limit int, typ string) (SearchResult, error) {
	_ = ctx
	return c.api.CollectedPageLimit(kind, page, limit, typ)
}

// CollectedLists 读取收藏的清单。
func (c *Client) CollectedLists(ctx context.Context, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.CollectedLists(page, limit)
}

// CollectAction 收藏或取消收藏一个实体。
// kind ∈ actor|code|series|director|maker|list，action ∈ collect|uncollect。
func (c *Client) CollectAction(ctx context.Context, kind, id, action string) (map[string]any, error) {
	_ = ctx
	return c.api.CollectAction(kind, id, action)
}

// BatchUncollectActors 批量取消收藏演员。
func (c *Client) BatchUncollectActors(ctx context.Context, ids []string) (map[string]any, error) {
	_ = ctx
	return c.api.BatchUncollectActors(ids)
}

// ListSimple 读取影片可加入的清单及加入状态。
func (c *Client) ListSimple(ctx context.Context, movieID string, page, limit int) (SearchResult, error) {
	_ = ctx
	return c.api.ListSimple(movieID, page, limit)
}

// ListMovieAction 把影片加入或移出清单。action ∈ add|remove。
func (c *Client) ListMovieAction(ctx context.Context, listID, movieID, action string) (map[string]any, error) {
	_ = ctx
	return c.api.ListMovieAction(listID, movieID, action)
}

// CreateList 新建清单并放入一部影片。
func (c *Client) CreateList(ctx context.Context, movieID, name string) (map[string]any, error) {
	_ = ctx
	return c.api.CreateList(movieID, name)
}

// UpdateListName 重命名清单。
func (c *Client) UpdateListName(ctx context.Context, listID, name string) (map[string]any, error) {
	_ = ctx
	return c.api.UpdateListName(listID, name)
}

// DeleteList 删除清单。
func (c *Client) DeleteList(ctx context.Context, listID string) (map[string]any, error) {
	_ = ctx
	return c.api.DeleteList(listID)
}
