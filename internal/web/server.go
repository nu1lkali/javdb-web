// Package web provides an optional local HTTP API and browser UI on top of the
// public SDK. It is opt-in: the CLI does not listen on any port unless `javdb web`
// is started. All upstream JavDB traffic remains outbound through the SDK.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nu1lkali/javdb-web/internal/session"
	"github.com/nu1lkali/javdb-web/internal/session/authstore"
	"github.com/nu1lkali/javdb-web/internal/storage/auth"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

//go:embed static/index.html static/app.js static/style.css
var staticFS embed.FS

// assetVersion changes on each process start so browsers always fetch the
// freshly embedded UI after a rebuild instead of serving a stale cached one.
var assetVersion = strconv.FormatInt(time.Now().UnixMilli(), 36)

// Server serves the embedded browser UI and a small JSON API backed by SDK methods.
type Server struct {
	client  *session.Client
	options *session.Options
	tasks   *taskManager
	logs    *logBuffer
	handler http.Handler
	// batchMu ensures only one batch/export task talks to JavDB at a time, so
	// concurrent user actions can never turn into high-frequency scraping.
	batchMu sync.Mutex
	// authMu serializes account-store mutations: auth.json is a read-modify-write
	// snapshot, so overlapping requests could otherwise drop each other's changes.
	authMu sync.Mutex
	// loginChallenges holds short-lived captcha challenges. The upstream key
	// stays server-side; the browser only receives an opaque challenge id and
	// the image it needs to display.
	loginChallenges *loginChallengeStore
	// checkMu serializes batch account checks. One sweep at a time keeps the
	// request rate at the intended pace and avoids two sweeps overwriting each
	// other's per-account results.
	checkMu sync.Mutex
	// upstreamMu/lastUpstream pace interactive requests so a burst of clicks
	// cannot outrun the documented human-like cadence.
	upstreamMu   sync.Mutex
	lastUpstream time.Time
	// listenHost is the host part of --addr, used by the Host allow-list so a
	// deliberately non-loopback bind keeps working while DNS rebinding does not.
	listenHost string
	// allowedHosts is the concrete set of Host header values accepted once the
	// bind address is known. It is nil until Run, where the address is final.
	allowedHosts map[string]bool
	// imageClient fetches covers and thumbnails for the browser. It shares the
	// session's resolved proxy, so images work wherever SDK requests work.
	imageClient *http.Client
	// discover caches the home feed sections. They are single-page reads with a
	// fixed sort, so serving them from memory for a few minutes is enough to stop
	// tab-hopping from turning into repeated scraping.
	discover *discoverCache
	// pool rotates public read requests over the stored accounts. One account
	// crawling thousands of pages looks like a scraper; dividing the load by the
	// number of accounts keeps each one below its own rate limit.
	pool *session.Pool
	// crawlState remembers which items each crawl scope already produced, so an
	// incremental run only reports what is new.
	crawlState *crawlStateStore
	// accountHealth keeps the last batch account check in memory. It is not
	// persisted: a stale "valid" badge from last week would be worse than none.
	accountHealth *accountHealthStore
	// pace is the live request window shared by batch tasks. Workers read it
	// before every wait instead of capturing a value when the task starts, so
	// adjusting the delay applies to a run that is already in flight.
	paceMu sync.RWMutex
	pace   paceWindow
	// magnetIndex persists successful magnet rows per crawl scope so a rerun
	// (even under another account) skips finished movies and merges the rest.
	magnetIndex *magnetIndexStore
	// modelMu guards the background captcha model installation state.
	modelMu         sync.Mutex
	modelInstalling bool
	modelError      string
}

// paceWindow is a [min,max] random gap between upstream requests.
type paceWindow struct {
	Min time.Duration
	Max time.Duration
}

// defaultPace matches the conservative defaults shown in the UI. It applies
// until a caller sets something else.
var defaultPace = paceWindow{Min: 4 * time.Second, Max: 8 * time.Second}

// setPace installs a new window and returns the clamped values, so a caller can
// echo back what will actually be used.
func (s *Server) setPace(minD, maxD time.Duration) paceWindow {
	if minD <= 0 {
		minD = defaultPace.Min
	}
	if maxD < minD {
		maxD = minD
	}
	s.paceMu.Lock()
	s.pace = paceWindow{Min: minD, Max: maxD}
	cur := s.pace
	s.paceMu.Unlock()
	return cur
}

// currentPace returns the window a worker should use right now.
func (s *Server) currentPace() paceWindow {
	s.paceMu.RLock()
	cur := s.pace
	s.paceMu.RUnlock()
	if cur.Min <= 0 {
		return defaultPace
	}
	return cur
}

// waitPace sleeps one random gap from the live window. Reading the window on
// every call is what makes a mid-run delay change take effect on the next
// request instead of the next task.
func (s *Server) waitPace(ctx context.Context) error {
	cur := s.currentPace()
	return waitOrDone(ctx, cur.Min, cur.Max)
}

// rebuildPool refreshes the rotation from auth.json. Called at startup and after
// every account change so a login, switch or removal applies immediately.
func (s *Server) rebuildPool() {
	var accounts []auth.Account
	if _, store, err := authstore.Open(); err == nil && store != nil {
		accounts = store.Accounts
	}
	s.pool = session.NewPool(s.client, accounts)
}

// coolIfRejected parks the account behind c when upstream rejected its token and
// reports whether it did, so the caller can switch accounts instead of retrying
// a dead one.
func (s *Server) coolIfRejected(c *session.Client, err error) bool {
	if err == nil || c == nil {
		return false
	}
	var rejected *javdb.AuthRequired
	if !errors.As(err, &rejected) {
		return false
	}
	s.pool.Cool(c)
	s.logf("warn", "账号 %d 的令牌被上游拒绝，暂时退出分流", c.AccountUserID())
	return true
}

// upstream returns the client for a public read. Personal data (watch list,
// favourites, marks) still goes through s.client so the UI keeps showing the
// account the user selected.
func (s *Server) upstream() *session.Client {
	if c := s.pool.Next(); c != nil {
		return c
	}
	return s.client
}

// upstreamRead runs a public read on the next rotating account. A stale account
// left in auth.json would otherwise fail every turn it gets, which looks like a
// broken feature rather than a dead token, so a rejected account is parked and
// the read is retried on the next one.
func upstreamRead[T any](s *Server, ctx context.Context, call func(*session.Client) (T, error)) (T, error) {
	var zero T
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		c := s.upstream()
		v, err := call(c)
		if err == nil {
			return v, nil
		}
		last = err
		// Only an auth rejection is worth a different account; a timeout or a 5xx
		// would burn another account for no reason.
		if !s.coolIfRejected(c, err) {
			return zero, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return zero, ctxErr
		}
	}
	return zero, last
}

// New builds a Server. The client is created through the CLI session so the web
// UI reuses the same config.toml, auth.json, device UUID and host selection.
func New(client *session.Client, options *session.Options) (*Server, error) {
	assets, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	s := &Server{
		client: client, options: options, tasks: newTaskManager(), logs: newLogBuffer(500),
		imageClient: newImageClient(client.Proxy()), discover: &discoverCache{},
		crawlState: newCrawlStateStore(), accountHealth: newAccountHealthStore(),
		loginChallenges: newLoginChallengeStore(), magnetIndex: newMagnetIndexStore(),
	}
	if s.options == nil {
		s.options = options
	}
	// Auth lifecycle notices (captcha model install, relogin retries) belong in
	// the Web log panel so a long crawl visibly explains what it is doing.
	s.options.AuthNotice = func(level, message string) { s.logf(level, "%s", message) }
	s.rebuildPool()
	if n := s.pool.Len(); n > 1 {
		s.logf("info", "账号分流已启用：%d 个账号轮换公开接口请求", n)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/options", s.handleOptions)
	mux.HandleFunc("GET /api/pace", s.handlePaceGet)
	mux.HandleFunc("POST /api/pace", s.handlePaceSet)
	mux.HandleFunc("GET /api/discover", s.paced(s.handleDiscover))
	mux.HandleFunc("GET /api/latest", s.paced(s.handleLatest))
	mux.HandleFunc("GET /api/lucky", s.paced(s.handleLucky))
	mux.HandleFunc("GET /api/reviews/hot", s.paced(s.handleHotReviews))
	mux.HandleFunc("GET /api/search", s.paced(s.handleSearch))
	mux.HandleFunc("GET /api/detail", s.paced(s.handleDetail))
	mux.HandleFunc("GET /api/magnets", s.paced(s.handleMagnets))
	mux.HandleFunc("GET /api/comments", s.paced(s.handleComments))
	mux.HandleFunc("GET /api/assets", s.paced(s.handleAssets))
	mux.HandleFunc("GET /api/related-lists", s.paced(s.handleRelatedLists))
	mux.HandleFunc("GET /api/list-info", s.paced(s.handleListInfo))
	mux.HandleFunc("GET /api/list-movies", s.paced(s.handleListMovies))
	mux.HandleFunc("GET /api/auth/accounts", s.handleAuthAccounts)
	mux.HandleFunc("POST /api/auth/login", s.paced(s.handleAuthLogin))
	mux.HandleFunc("POST /api/auth/captcha", s.paced(s.handleAuthCaptcha))
	mux.HandleFunc("POST /api/auth/login/captcha", s.paced(s.handleAuthCaptchaLogin))
	mux.HandleFunc("POST /api/auth/use", s.handleAuthUse)
	mux.HandleFunc("POST /api/auth/remove", s.handleAuthRemove)
	mux.HandleFunc("GET /api/auth/check", s.paced(s.handleAuthCheck))
	mux.HandleFunc("POST /api/auth/check-all", s.handleAuthCheckAll)
	mux.HandleFunc("POST /api/auth/check", s.handleAuthCheckOne)
	mux.HandleFunc("GET /api/models/captcha", s.handleCaptchaModelGet)
	mux.HandleFunc("POST /api/models/captcha/install", s.handleCaptchaModelInstall)
	mux.HandleFunc("GET /api/magnet-index", s.handleMagnetIndexList)
	mux.HandleFunc("POST /api/magnet-index/clear", s.handleMagnetIndexClear)
	mux.HandleFunc("GET /api/config", s.handleConfigGet)
	mux.HandleFunc("POST /api/config", s.handleConfigSet)
	mux.HandleFunc("GET /api/browse", s.paced(s.handleBrowse))
	mux.HandleFunc("GET /api/tags", s.paced(s.handleTags))
	mux.HandleFunc("GET /api/entity", s.paced(s.handleEntity))
	mux.HandleFunc("GET /api/rankings", s.paced(s.handleRankings))
	mux.HandleFunc("GET /api/top250", s.paced(s.handleTop250))
	mux.HandleFunc("GET /api/actors", s.paced(s.handleActors))
	mux.HandleFunc("GET /api/actors/recommend", s.paced(s.handleActorsRecommend))
	mux.HandleFunc("GET /api/series/letters", s.paced(s.handleSeriesLetters))
	mux.HandleFunc("GET /api/series", s.paced(s.handleSeriesList))
	mux.HandleFunc("GET /api/makers", s.paced(s.handleMakersList))
	mux.HandleFunc("GET /api/directors", s.paced(s.handleDirectorsList))
	mux.HandleFunc("GET /api/publisher", s.paced(s.handlePublisher))
	mux.HandleFunc("GET /api/publisher-movies", s.paced(s.handlePublisherMovies))
	mux.HandleFunc("GET /api/articles", s.paced(s.handleArticles))
	mux.HandleFunc("GET /api/article", s.paced(s.handleArticle))
	mux.HandleFunc("GET /api/recommend-periods", s.paced(s.handleRecommendPeriods))
	mux.HandleFunc("GET /api/recommend-period", s.paced(s.handleRecommendPeriod))
	mux.HandleFunc("GET /api/reviews/discover", s.paced(s.handleReviewsDiscover))
	mux.HandleFunc("GET /api/search/magnet", s.paced(s.handleSearchMagnet))
	mux.HandleFunc("GET /api/search/advanced", s.paced(s.handleAdvancedSearch))
	mux.HandleFunc("GET /api/search/advanced/suggestions", s.paced(s.handleAdvancedSuggestions))
	mux.HandleFunc("GET /api/users", s.handleUserProfile)
	mux.HandleFunc("GET /api/users/additional", s.handleUserAdditional)
	mux.HandleFunc("POST /api/collect", s.paced(s.handleCollect))
	mux.HandleFunc("POST /api/collect/batch-uncollect", s.handleBatchUncollect)
	mux.HandleFunc("GET /api/collected", s.handleCollected)
	mux.HandleFunc("GET /api/collected/lists", s.handleCollectedLists)
	mux.HandleFunc("GET /api/movie/lists", s.handleMovieLists)
	mux.HandleFunc("POST /api/list/movie-action", s.paced(s.handleListMovieAction))
	mux.HandleFunc("POST /api/list/create", s.paced(s.handleListCreate))
	mux.HandleFunc("POST /api/list/rename", s.paced(s.handleListRename))
	mux.HandleFunc("POST /api/list/delete", s.paced(s.handleListDelete))
	mux.HandleFunc("POST /api/review/delete", s.paced(s.handleReviewDelete))
	mux.HandleFunc("POST /api/review/like", s.paced(s.handleReviewLike))
	mux.HandleFunc("GET /api/my-lists", s.paced(s.handleMyLists))
	mux.HandleFunc("GET /api/user", s.paced(s.handleUserList))
	mux.HandleFunc("POST /api/mark", s.paced(s.handleMark))
	mux.HandleFunc("POST /api/unmark", s.paced(s.handleUnmark))
	mux.HandleFunc("POST /api/export-all", s.handleExportAll)
	mux.HandleFunc("GET /api/crawl/dimensions", s.handleCrawlDimensions)
	mux.HandleFunc("GET /api/crawl/state", s.handleCrawlState)
	mux.HandleFunc("POST /api/crawl/reset", s.handleCrawlReset)
	mux.HandleFunc("POST /api/magnets-export", s.handleMagnetsExport)
	mux.HandleFunc("GET /api/tasks", s.handleTasksList)
	mux.HandleFunc("POST /api/tasks", s.handleTaskCreate)
	mux.HandleFunc("GET /api/tasks/{id}", s.handleTaskGet)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", s.handleTaskCancel)
	mux.HandleFunc("POST /api/tasks/{id}/retry", s.handleTaskRetry)
	mux.HandleFunc("GET /api/tasks/{id}/download", s.handleTaskDownload)
	mux.HandleFunc("POST /api/tasks/{id}/delete", s.handleTaskDelete)
	mux.HandleFunc("GET /api/tasks/{id}/detail", s.handleTaskDetail)
	mux.HandleFunc("GET /api/logs", s.handleLogsRecent)
	mux.HandleFunc("POST /api/logs/clear", s.handleLogsClear)
	mux.HandleFunc("GET /api/logs/stream", s.handleLogStream)
	mux.HandleFunc("GET /api/image", s.handleImage)
	// Static assets must not be cached: the UI is embedded in the binary and
	// changes on every rebuild, while browsers would otherwise keep stale JS.
	fileServer := http.FileServer(http.FS(assets))
	noCache := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
			next.ServeHTTP(w, r)
		})
	}
	indexHTML, _ := staticFS.ReadFile("static/index.html")
	indexHTML = []byte(strings.ReplaceAll(string(indexHTML), "__ASSET_VER__", assetVersion))
	mux.Handle("/", noCache(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(indexHTML)
			return
		}
		fileServer.ServeHTTP(w, r)
	})))
	s.handler = recoverMiddleware(s.guard(mux))
	s.logf("info", "本地 Web 服务已就绪，等待请求")
	return s, nil
}

// Handler exposes the root handler (used by tests and embedding callers).
func (s *Server) Handler() http.Handler { return s.handler }

// Run starts the HTTP server on addr until ctx is cancelled. Graceful shutdown
// uses a 5s timeout so in-flight API calls to JavDB can finish.
func (s *Server) Run(ctx context.Context, addr string) error {
	// Remember the explicitly configured host so the guard allows a non-loopback
	// bind while still rejecting DNS-rebinding Host headers. The address is only
	// final here, so the accepted Host set is derived once, before listening.
	s.listenHost = hostOnly(addr)
	s.allowedHosts = buildAllowedHosts(addr)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.ListenAndServe() }()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		return nil
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	authed := s.client.Token() != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"authenticated": authed,
		"message":       "local web API is running",
	})
}

func (s *Server) handleOptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"zones": []map[string]string{
			{"value": "", "label": "全部 / All"},
			{"value": "censored", "label": "Censored"},
			{"value": "uncensored", "label": "Uncensored"},
			{"value": "western", "label": "Western"},
			{"value": "fc2", "label": "FC2"},
		},
		"types": []map[string]string{
			{"value": "movie", "label": "影片 / Movies"},
			{"value": "code", "label": "番号 / Codes"},
			{"value": "series", "label": "系列 / Series"},
			{"value": "actor", "label": "演员 / Actors"},
			{"value": "maker", "label": "片商 / Makers"},
			{"value": "director", "label": "导演 / Directors"},
			{"value": "list", "label": "片单 / Lists"},
		},
		"sorts": []map[string]string{
			{"value": "", "label": "默认 / Default"},
			{"value": "relevance", "label": "Relevance"},
			{"value": "release", "label": "Release date"},
			{"value": "score", "label": "Score"},
			{"value": "update", "label": "Recently updated"},
			{"value": "hit", "label": "Popularity"},
		},
		"filters": []map[string]string{
			{"value": "", "label": "无 / None"},
			{"value": "can_play", "label": "Can play"},
			{"value": "magnets", "label": "Has magnets"},
			{"value": "subtitle", "label": "Has subtitle"},
			{"value": "single", "label": "Single"},
		},
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "query parameter q is required")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	opt := javdb.SearchOptions{
		Page:     page,
		Limit:    limit,
		Zone:     r.URL.Query().Get("zone"),
		Sort:     r.URL.Query().Get("sort"),
		FilterBy: r.URL.Query().Get("filter_by"),
		Type:     r.URL.Query().Get("type"),
	}
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.Search(r.Context(), q, opt)
	})
	if err != nil {
		s.logf("error", "搜索「%s」失败：%v", q, err)
		writeAPIError(w, err)
		return
	}
	key := searchTypeKey(opt.Type)
	items := res.Named(key)
	if opt.Type == "" || opt.Type == "movie" {
		items = res.Movies()
	}
	s.logf("info", "搜索「%s」第 %d 页 → %d 条", q, normalizedPage(page), len(items))
	writeJSON(w, http.StatusOK, map[string]any{
		"keyword": q,
		"key":     key,
		"page":    normalizedPage(page),
		"items":   nonNil(items),
	})
}

func (s *Server) handleDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	detail, err := upstreamRead(s, r.Context(), func(c *session.Client) (map[string]any, error) {
		return c.MovieDetail(r.Context(), id)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleMagnets returns magnets for one movie. With v=2 it reads the v2
// endpoint, which carries extra resource kinds (ED2K and similar) alongside the
// torrent list, so the UI can offer them without a second round trip.
func (s *Server) handleMagnets(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	if r.URL.Query().Get("v") == "2" {
		bundle, err := upstreamRead(s, r.Context(), func(c *session.Client) (map[string][]map[string]any, error) {
			return c.MovieMagnetsEx(r.Context(), id)
		})
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items":  nonNil(bundle["magnets"]),
			"ed2k":   nonNil(bundle["ed2k"]),
			"uris":   magnetURIs(bundle["magnets"]),
			"groups": magnetGroupNames(bundle),
		})
		return
	}
	magnets, err := upstreamRead(s, r.Context(), func(c *session.Client) ([]map[string]any, error) {
		return c.MovieMagnets(r.Context(), id)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	cnsub := r.URL.Query().Get("cnsub") == "true"
	hd := r.URL.Query().Get("hd") == "true"
	minSize, _ := strconv.Atoi(r.URL.Query().Get("min_size"))
	magnets = javdb.FilterMagnets(magnets, cnsub, hd, minSize)
	best := r.URL.Query().Get("best") == "true"
	if best {
		magnets = javdb.RankMagnets(magnets, 1)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": nonNil(magnets),
		"uris":  magnetURIs(magnets),
	})
}

func (s *Server) handleComments(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := upstreamRead(s, r.Context(), func(c *session.Client) ([]map[string]any, error) {
		return c.MovieComments(r.Context(), id, page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(items)})
}

func (s *Server) handleAssets(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	items, err := upstreamRead(s, r.Context(), func(c *session.Client) ([]javdb.MovieAsset, error) {
		return c.MovieAssets(r.Context(), id)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(items)})
}

// handleRelatedLists returns public playlists that contain a movie.
func (s *Server) handleRelatedLists(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.RelatedLists(r.Context(), id, page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": nonNil(res.Named("lists")),
		"page":  normalizedPage(page),
	})
}

// handleListInfo returns the metadata of a playlist.
func (s *Server) handleListInfo(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	info, err := upstreamRead(s, r.Context(), func(c *session.Client) (map[string]any, error) {
		return c.ListInfo(r.Context(), id)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleListMovies returns one page of movies inside a playlist.
func (s *Server) handleListMovies(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "query parameter id is required")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	opt := javdb.EntityMoviesOptions{
		Zone:  r.URL.Query().Get("zone"),
		Page:  page,
		Limit: limit,
		Sort:  r.URL.Query().Get("sort"),
		Order: r.URL.Query().Get("order"),
	}
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.EntityMovies(r.Context(), "list", id, opt)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": nonNil(res.Movies()),
		"page":  normalizedPage(page),
	})
}

func searchTypeKey(t string) string {
	switch t {
	case "code":
		return "codes"
	case "series":
		return "series"
	case "actor":
		return "actors"
	case "maker":
		return "makers"
	case "director":
		return "directors"
	case "list":
		return "lists"
	default:
		return "movies"
	}
}

func magnetURIs(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if uri := javdb.MagnetURI(item); uri != "" {
			out = append(out, uri)
		}
	}
	return out
}

// magnetGroupNames lists the resource kinds a v2 response actually carried, so
// an unexpected key shows up in the UI instead of being silently dropped.
func magnetGroupNames(bundle map[string][]map[string]any) []string {
	out := make([]string, 0, len(bundle))
	for k, v := range bundle {
		if len(v) > 0 {
			out = append(out, k)
		}
	}
	return out
}

func normalizedPage(page int) int {
	if page <= 0 {
		return 1
	}
	return page
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	// Marshal before writing the status: encoding after WriteHeader would leave a
	// 200 with an empty body, which looks like a successful empty response and is
	// far harder to diagnose than a plain 500.
	body, err := json.Marshal(payload)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"ok":false,"error":"response encoding failed"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
	_, _ = w.Write([]byte("\n"))
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

// writeAPIError maps SDK errors into stable HTTP statuses.
func writeAPIError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var authErr *javdb.AuthRequired
	if errors.As(err, &authErr) {
		status = http.StatusUnauthorized
	}
	var loginErr *session.LoginError
	if errors.As(err, &loginErr) {
		status = http.StatusUnauthorized
	}
	if captchaRequired(err) {
		writeError(w, http.StatusConflict, "服务端要求验证码登录，请重新获取验证码后提交")
		return
	}
	writeError(w, status, fmt.Sprintf("%v", err))
}

func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("internal error: %v", rec))
			}
		}()
		next.ServeHTTP(w, r)
	})
}
