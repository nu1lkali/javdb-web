package web

import (
	"net/http"
	"strconv"

	"github.com/nu1lkali/javdb-web/internal/session"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

// handleLatest serves one page of the "recently updated" dimension. It is a
// separate upstream read from tag browsing: it sorts the whole zone by release
// or update time instead of applying a tag mask, which is what the latest view
// in the UI needs.
func (s *Server) handleLatest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	opt := javdb.LatestOptions{
		Type: q.Get("type"), FilterBy: q.Get("filter_by"), SortBy: q.Get("sort_by"),
		Page: page, Limit: limit,
	}
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.MoviesLatest(r.Context(), opt)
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

// handleLucky returns one batch of random movies for the "surprise me" action.
func (s *Server) handleLucky(w http.ResponseWriter, r *http.Request) {
	res, err := upstreamRead(s, r.Context(), func(c *session.Client) (javdb.SearchResult, error) {
		return c.MoviesLucky(r.Context())
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(res.Movies())})
}

// handleHotReviews returns hot reviews for a period. Reviews can be attached to
// a movie, so the payload keeps whatever the upstream sends instead of forcing
// one shape that would drop fields.
func (s *Server) handleHotReviews(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	data, err := upstreamRead(s, r.Context(), func(c *session.Client) (map[string][]map[string]any, error) {
		return c.HotReviews(r.Context(), q.Get("period"), page, limit)
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period": q.Get("period"),
		"items":  nonNil(data["reviews"]),
		"keys":   reviewKeys(data),
	})
}

// reviewKeys lets the UI see which top-level lists the upstream returned, which
// keeps an unexpected shape debuggable instead of silently empty.
func reviewKeys(data map[string][]map[string]any) []string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	return keys
}
