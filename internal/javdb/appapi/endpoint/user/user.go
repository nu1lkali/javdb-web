package user

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nu1lkali/javdb-web/internal/common/scalar"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/client"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/codec"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/endpoint/movie"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/model"
)

// CollectionSpecs maps collection kind → (path, response list key).
// collected_lists is intentionally omitted (server 500).
var CollectionSpecs = map[string]struct {
	Path string
	Key  string
}{
	"actors":    {"/api/v1/users/collected_actors", "actors"},
	"series":    {"/api/v1/users/collected_series", "series"},
	"codes":     {"/api/v1/users/collected_codes", "codes"},
	"makers":    {"/api/v1/users/collected_makers", "makers"},
	"directors": {"/api/v1/users/collected_directors", "directors"},
}

// UserEndpoint 提供用户 review、标记与收藏 capability。
type UserEndpoint struct {
	c     *client.Client
	movie *movie.MovieEndpoint
}

// NewUser 用共享 transport 与 movie capability 构造 user capability。
func NewUser(c *client.Client, movie *movie.MovieEndpoint) *UserEndpoint {
	return &UserEndpoint{c: c, movie: movie}
}

// AllPages aggregates pages until empty, de-duplicating by id.
func AllPages(fetch func(page int) ([]map[string]any, error), maxPages int) ([]map[string]any, error) {
	if maxPages <= 0 {
		maxPages = 100
	}
	var out []map[string]any
	seen := map[string]bool{}
	for page := 1; page <= maxPages; page++ {
		items, err := fetch(page)
		if err != nil {
			return out, err
		}
		if len(items) == 0 {
			break
		}
		for _, it := range items {
			id := scalar.String(it["id"])
			if id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			out = append(out, it)
		}
	}
	return out, nil
}

// ReviewMoviesPage is one page of GET /api/v2/users/review_movies.
func (e *UserEndpoint) ReviewMoviesPage(status string, page int) ([]map[string]any, error) {
	if page <= 0 {
		page = 1
	}
	var data map[string]json.RawMessage
	if err := e.c.GetJSON("/api/v2/users/review_movies", map[string]string{
		"status": status,
		"page":   strconv.Itoa(page),
	}, &data); err != nil {
		return nil, err
	}
	return codec.ObjectArray(data["movies"]), nil
}

// WatchedMovies returns all watched (看過) movies.
func (e *UserEndpoint) WatchedMovies() ([]map[string]any, error) {
	return AllPages(func(p int) ([]map[string]any, error) {
		return e.ReviewMoviesPage("watched", p)
	}, 100)
}

// WantMovies returns all want_watch (想看) movies.
func (e *UserEndpoint) WantMovies() ([]map[string]any, error) {
	return AllPages(func(p int) ([]map[string]any, error) {
		return e.ReviewMoviesPage("want_watch", p)
	}, 100)
}

// Mark posts POST /api/v1/movies/{id}/reviews. status ∈ watched|want_watch.
func (e *UserEndpoint) Mark(movieID, status string, score int, content string) (map[string]any, error) {
	if status != "watched" && status != "want_watch" {
		return nil, fmt.Errorf("status must be watched or want_watch")
	}
	var data map[string]json.RawMessage
	if err := e.c.PostFormJSON("/api/v1/movies/"+movieID+"/reviews", map[string]string{
		"status":  status,
		"score":   strconv.Itoa(score),
		"content": content,
	}, &data); err != nil {
		return nil, err
	}
	if raw, ok := data["review"]; ok && len(raw) > 0 && string(raw) != "null" {
		var rev map[string]any
		if err := json.Unmarshal(raw, &rev); err == nil {
			return rev, nil
		}
	}
	out := map[string]any{}
	for k, v := range data {
		var x any
		_ = json.Unmarshal(v, &x)
		out[k] = x
	}
	return out, nil
}

// reviewID 把 detail 响应里的 review id 格式化为十进制字符串。review id 是大整数，经
// map[string]any 解码后是 float64，若用 fmt.Sprint 会输出科学计数法（如 2.44850177e+08），
// 导致 DELETE 打到不存在的 review 而被服务端拒绝；这里经 scalar.Int64 取整后再格式化。
func reviewID(rev map[string]any) string {
	if rev == nil {
		return ""
	}
	id, ok := scalar.Int64(rev["id"])
	if !ok || id <= 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// Unmark deletes the user's review for a movie. Returns false if none.
func (e *UserEndpoint) Unmark(movieID string) (bool, error) {
	detail, err := e.movie.MovieDetail(movieID)
	if err != nil {
		return false, err
	}
	rev, _ := detail["review"].(map[string]any)
	if rev == nil {
		// review may be nested raw
		if raw, ok := detail["review"]; ok && raw != nil {
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &rev)
		}
	}
	if rev == nil {
		return false, nil
	}
	rid := reviewID(rev)
	if rid == "" {
		return false, nil
	}
	if err := e.c.DeleteJSON("/api/v1/movies/"+movieID+"/reviews/"+rid, nil, nil); err != nil {
		return false, err
	}
	return true, nil
}

// CollectedPage is one page of a user collection kind.
func (e *UserEndpoint) CollectedPage(kind string, page int) ([]map[string]any, error) {
	spec, ok := CollectionSpecs[kind]
	if !ok {
		return nil, fmt.Errorf("collection kind must be one of actors|series|codes|makers|directors")
	}
	if page <= 0 {
		page = 1
	}
	var data map[string]json.RawMessage
	if err := e.c.GetJSON(spec.Path, map[string]string{"page": strconv.Itoa(page)}, &data); err != nil {
		return nil, err
	}
	return codec.ObjectArray(data[spec.Key]), nil
}

// Collected aggregates all pages of a collection kind.
func (e *UserEndpoint) Collected(kind string) ([]map[string]any, error) {
	if _, ok := CollectionSpecs[kind]; !ok {
		return nil, fmt.Errorf("collection kind must be one of actors|series|codes|makers|directors")
	}
	return AllPages(func(p int) ([]map[string]any, error) {
		return e.CollectedPage(kind, p)
	}, 100)
}

// RecentViewed returns GET /api/v1/users/recent_viewed movies (unpaged).
func (e *UserEndpoint) RecentViewed() ([]map[string]any, error) {
	var data map[string]json.RawMessage
	if err := e.c.GetJSON("/api/v1/users/recent_viewed", nil, &data); err != nil {
		return nil, err
	}
	return codec.ObjectArray(data["movies"]), nil
}

// collectPaths 把实体种类映射到它的收藏动作前缀。上游把「收藏/取消收藏」统一挂在
// 实体自身的 collect_actions 上，动作名放在表单的 name 字段里。
var collectPaths = map[string]string{
	"actor":    "/api/v1/actors/",
	"code":     "/api/v1/codes/",
	"series":   "/api/v1/series/",
	"director": "/api/v1/directors/",
	"maker":    "/api/v1/makers/",
	"list":     "/api/v1/lists/",
}

// CollectAction 收藏或取消收藏一个实体。
// kind ∈ actor|code|series|director|maker|list，action ∈ collect|uncollect。
func (e *UserEndpoint) CollectAction(kind, id, action string) (map[string]any, error) {
	prefix, ok := collectPaths[kind]
	if !ok {
		return nil, fmt.Errorf("collect kind must be one of actor|code|series|director|maker|list")
	}
	if action != "collect" && action != "uncollect" {
		return nil, fmt.Errorf("action must be collect or uncollect")
	}
	var out map[string]any
	if err := e.c.PostFormJSON(prefix+id+"/collect_actions", map[string]string{"name": action}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// BatchUncollectActors 批量取消收藏演员。ids 为空时直接拒绝，避免把一次误点变成
// 一次「全部取消」的上游请求。
func (e *UserEndpoint) BatchUncollectActors(ids []string) (map[string]any, error) {
	clean := make([]string, 0, len(ids))
	for _, id := range ids {
		if s := strings.TrimSpace(id); s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return nil, fmt.Errorf("ids is required")
	}
	var out map[string]any
	if err := e.c.DeleteFormJSON("/api/v1/actors/batch_uncollection",
		map[string]string{"ids": strings.Join(clean, ",")}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CollectedPageLimit 读取一页收藏，带 limit 与类型筛选，并返回完整响应体，便于
// 前端拿到总数等分页字段。kind ∈ actors|series|codes|makers|directors。
func (e *UserEndpoint) CollectedPageLimit(kind string, page, limit int, typ string) (model.SearchResult, error) {
	spec, ok := CollectionSpecs[kind]
	if !ok {
		return nil, fmt.Errorf("collection kind must be one of actors|series|codes|makers|directors")
	}
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 30
	}
	params := map[string]string{
		"page":  strconv.Itoa(page),
		"limit": strconv.Itoa(limit),
	}
	if typ != "" {
		params["type"] = typ
	}
	var out model.SearchResult
	if err := e.c.GetJSON(spec.Path, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CollectedLists 读取收藏的清单。它与其它收藏走不同的响应形状，因此单独一条路径。
func (e *UserEndpoint) CollectedLists(page, limit int) (model.SearchResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 30
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/users/collected_lists", map[string]string{
		"page": strconv.Itoa(page), "limit": strconv.Itoa(limit),
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListSimple 读取影片可加入的清单，响应里带「是否已加入」标记。
func (e *UserEndpoint) ListSimple(movieID string, page, limit int) (model.SearchResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 24
	}
	var out model.SearchResult
	if err := e.c.GetJSON("/api/v1/lists/simple", map[string]string{
		"movie_id": movieID, "page": strconv.Itoa(page), "limit": strconv.Itoa(limit),
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListMovieAction 把影片加入或移出清单。action ∈ add|remove。
func (e *UserEndpoint) ListMovieAction(listID, movieID, action string) (map[string]any, error) {
	if action != "add" && action != "remove" {
		return nil, fmt.Errorf("action must be add or remove")
	}
	var out map[string]any
	if err := e.c.PostFormJSON("/api/v1/lists/"+listID+"/movie_actions", map[string]string{
		"movie_id": movieID, "name": action,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateList 新建清单，并把 movieID 直接放进去。
func (e *UserEndpoint) CreateList(movieID, name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	var out map[string]any
	if err := e.c.PostFormJSON("/api/v1/lists", map[string]string{
		"movie_id": movieID, "name": name,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateListName 重命名清单。上游把新名字放在 query 里。
func (e *UserEndpoint) UpdateListName(listID, name string) (map[string]any, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	var out map[string]any
	if err := e.c.PatchJSON("/api/v1/lists/"+listID, map[string]string{"name": name}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteList 删除清单。
func (e *UserEndpoint) DeleteList(listID string) (map[string]any, error) {
	var out map[string]any
	if err := e.c.DeleteJSON("/api/v1/lists/"+listID, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}
