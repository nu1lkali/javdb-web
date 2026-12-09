package web

import (
	"net/http"
	"strconv"

	"github.com/nu1lkali/javdb-web/internal/session"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

// catalogList picks the first non-empty list from a response. Upstream names the
// array after the entity it returns, and a few endpoints changed that key over
// time, so trying the known names beats hard-coding one and silently returning
// nothing when it moves.
func catalogList(res javdb.SearchResult, keys ...string) []map[string]any {
	for _, k := range keys {
		if items := res.Named(k); len(items) > 0 {
			return items
		}
	}
	return nil
}

// catalogKeys reports which top-level arrays the response carried, so an
// unexpected shape is visible in the UI instead of looking like an empty page.
func catalogKeys(res javdb.SearchResult) []string {
	keys := make([]string, 0, len(res))
	for k := range res {
		keys = append(keys, k)
	}
	return keys
}

// writeCatalogPage is the shared response for every paged catalog endpoint.
func writeCatalogPage(w http.ResponseWriter, page int, items []map[string]any, res javdb.SearchResult) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": nonNil(items),
		"page":  normalizedPage(page),
		"keys":  catalogKeys(res),
	})
}

// handleActors serves the actor directory. Type and gender map straight to the
// upstream zones; the body-measurement fields are optional "min,max" ranges.
func (s *Server) handleActors(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	opt := javdb.ActorsOptions{
		Type: q.Get("type"), Gender: q.Get("gender"),
		Age: q.Get("age"), Height: q.Get("height"), Cup: q.Get("cup"),
		Bust: q.Get("bust"), Waist: q.Get("waist"), Hips: q.Get("hips"),
		SortBy: q.Get("sort_by"), Page: page, Limit: limit,
	}
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.ActorsPage(r.Context(), opt)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "actors", "items"), res)
}

// handleActorsRecommend serves the actor recommendation strip.
func (s *Server) handleActorsRecommend(w http.ResponseWriter, r *http.Request) {
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.ActorsRecommend(r.Context())
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, 1, catalogList(res, "actors", "recommend", "items"), res)
}

// handleSeriesLetters serves the series alphabet index.
func (s *Server) handleSeriesLetters(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.SeriesLetters(r.Context(), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "letters", "series", "items"), res)
}

// handleSeriesList serves the series directory.
func (s *Server) handleSeriesList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.SeriesPage(r.Context(), q.Get("type"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "series", "items"), res)
}

// handleMakersList serves the studio directory.
func (s *Server) handleMakersList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.MakersPage(r.Context(), q.Get("type"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "makers", "items"), res)
}

// handleDirectorsList serves the director directory.
func (s *Server) handleDirectorsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.DirectorsPage(r.Context(), q.Get("type"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "directors", "items"), res)
}

// handlePublisher serves one publisher profile.
func (s *Server) handlePublisher(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}
	data, err := upstreamRead(s, r.Context(), func(c *session.Client) (map[string]any, error) {
		return c.PublisherInfo(r.Context(), id)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// handlePublisherMovies serves the movies under a publisher.
func (s *Server) handlePublisherMovies(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.PublisherMovies(r.Context(), id, q.Get("type"), q.Get("filter_by"),
			q.Get("sort_by"), q.Get("order_by"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, res.Movies(), res)
}

// handleArticles serves the article list.
func (s *Server) handleArticles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.Articles(r.Context(), q.Get("author_id"), q.Get("category_id"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "articles", "items"), res)
}

// handleArticle serves one article.
func (s *Server) handleArticle(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}
	data, err := upstreamRead(s, r.Context(), func(c *session.Client) (map[string]any, error) {
		return c.ArticleDetail(r.Context(), id)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// handleRecommendPeriods serves the list of past recommendation issues.
func (s *Server) handleRecommendPeriods(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.RecommendPeriods(r.Context(), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "periods", "recommend_periods", "items"), res)
}

// handleRecommendPeriod serves one issue of the past recommendations.
func (s *Server) handleRecommendPeriod(w http.ResponseWriter, r *http.Request) {
	period, _ := strconv.Atoi(r.URL.Query().Get("period"))
	if period <= 0 {
		writeError(w, http.StatusBadRequest, "period is required")
		return
	}
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.RecommendPeriodMovies(r.Context(), period)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, 1, res.Movies(), res)
}

// handleReviewsDiscover serves the short-review feed. mode=weekly|monthly hits
// the ranking endpoint instead of the random discover stream, because both are
// shown on the same page behind one tab switch.
func (s *Server) handleReviewsDiscover(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := q.Get("mode")
	page, _ := strconv.Atoi(q.Get("page"))
	if mode == "weekly" || mode == "monthly" {
		res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
			return c.ReviewsRanking(r.Context(), mode, page)
		})
		if err != nil {
			writeAPIError(w, err)
			return
		}
		writeCatalogPage(w, page, catalogList(res, "reviews", "items"), res)
		return
	}
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.ReviewsDiscover(r.Context())
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, 1, catalogList(res, "reviews", "items"), res)
}

// handleSearchMagnet serves magnet keyword search.
func (s *Server) handleSearchMagnet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.SearchMagnet(r.Context(), q.Get("q"), q.Get("sort_by"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "magnets", "items"), res)
}

// advancedSearchParams copies only the fields the caller actually set, because
// the upstream treats an empty string as a filter value and would narrow the
// result to nothing.
func advancedSearchParams(q map[string][]string) map[string]string {
	get := func(k string) string {
		if v, ok := q[k]; ok && len(v) > 0 {
			return v[0]
		}
		return ""
	}
	out := map[string]string{}
	for _, k := range []string{
		"type", "qm", "sort_by", "page", "limit", "q",
		"released_start", "released_end", "score_min", "score_max",
		"actor_ids", "maker_id", "series_id", "director_id", "publisher_id",
		"tag_ids",
	} {
		if v := get(k); v != "" {
			out[k] = v
		}
	}
	for _, k := range []string{
		"can_play", "downloadable", "has_cnsub", "is_single",
		"has_preview_images", "has_preview_video",
	} {
		if get(k) == "1" {
			out[k] = "1"
		}
	}
	return out
}

// handleAdvancedSearch serves the multi-condition search form.
func (s *Server) handleAdvancedSearch(w http.ResponseWriter, r *http.Request) {
	params := advancedSearchParams(r.URL.Query())
	page, _ := strconv.Atoi(params["page"])
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.AdvancedSearch(r.Context(), params)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, res.Movies(), res)
}

// handleAdvancedSuggestions serves the entity autocomplete behind the advanced
// search form.
func (s *Server) handleAdvancedSuggestions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.AdvancedSuggestions(r.Context(), q.Get("kind"), q.Get("q"), q.Get("type"))
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind":  q.Get("kind"),
		"items": nonNil(catalogList(res, "actors", "makers", "series", "directors", "publishers", "items")),
		"keys":  catalogKeys(res),
	})
}

// handleUserProfile serves the signed-in account profile.
func (s *Server) handleUserProfile(w http.ResponseWriter, r *http.Request) {
	data, err := s.client.UserInfo(r.Context())
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// handleUserAdditional serves the account's extra counters.
func (s *Server) handleUserAdditional(w http.ResponseWriter, r *http.Request) {
	data, err := s.client.UserAdditional(r.Context())
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}
