package web

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// handleCollect toggles collection state for one entity. The entity kind picks
// the upstream path, so one endpoint covers actors, codes, series, directors,
// makers and lists.
func (s *Server) handleCollect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.ID == "" {
		writeError(w, http.StatusBadRequest, "id is required")
		return
	}
	if req.Action == "" {
		req.Action = "collect"
	}
	res, err := s.client.CollectAction(r.Context(), req.Kind, req.ID, req.Action)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleBatchUncollect removes several collected actors in one request.
func (s *Server) handleBatchUncollect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "ids is required")
		return
	}
	res, err := s.client.BatchUncollectActors(r.Context(), req.IDs)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleCollected serves one page of a collection kind.
func (s *Server) handleCollected(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := s.client.CollectedPage(r.Context(), kind, page, limit, q.Get("type"))
	if err != nil {
		writeAPIError(w, err)
		return
	}
	key := kind
	items := catalogList(res, key, "items")
	if len(items) == 0 {
		items = catalogList(res, "actors", "series", "codes", "makers", "directors", "lists", "items")
	}
	writeCatalogPage(w, page, items, res)
}

// handleCollectedLists serves collected playlists, which use a different path
// from the other collection kinds.
func (s *Server) handleCollectedLists(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := s.client.CollectedLists(r.Context(), page, limit)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "lists", "items"), res)
}

// handleMovieLists lists the playlists a movie can be added to, including
// whether it is already in each one.
func (s *Server) handleMovieLists(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	movieID := q.Get("movie_id")
	if movieID == "" {
		writeError(w, http.StatusBadRequest, "movie_id is required")
		return
	}
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := s.client.ListSimple(r.Context(), movieID, page, limit)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeCatalogPage(w, page, catalogList(res, "lists", "items"), res)
}

// handleListMovieAction adds or removes a movie from a playlist.
func (s *Server) handleListMovieAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ListID  string `json:"list_id"`
		MovieID string `json:"movie_id"`
		Action  string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.ListID == "" || req.MovieID == "" {
		writeError(w, http.StatusBadRequest, "list_id and movie_id are required")
		return
	}
	res, err := s.client.ListMovieAction(r.Context(), req.ListID, req.MovieID, req.Action)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleListCreate creates a playlist and drops the given movie into it.
func (s *Server) handleListCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MovieID string `json:"movie_id"`
		Name    string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	res, err := s.client.CreateList(r.Context(), req.MovieID, req.Name)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleListRename renames a playlist.
func (s *Server) handleListRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ListID string `json:"list_id"`
		Name   string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.ListID == "" || req.Name == "" {
		writeError(w, http.StatusBadRequest, "list_id and name are required")
		return
	}
	res, err := s.client.UpdateListName(r.Context(), req.ListID, req.Name)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleListDelete deletes a playlist.
func (s *Server) handleListDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ListID string `json:"list_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.ListID == "" {
		writeError(w, http.StatusBadRequest, "list_id is required")
		return
	}
	res, err := s.client.DeleteList(r.Context(), req.ListID)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleReviewDelete removes one review by id.
func (s *Server) handleReviewDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MovieID  string `json:"movie_id"`
		ReviewID string `json:"review_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.MovieID == "" || req.ReviewID == "" {
		writeError(w, http.StatusBadRequest, "movie_id and review_id are required")
		return
	}
	res, err := s.client.DeleteReview(r.Context(), req.MovieID, req.ReviewID)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// handleReviewLike toggles a like on a review.
func (s *Server) handleReviewLike(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MovieID  string `json:"movie_id"`
		ReviewID string `json:"review_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.MovieID == "" || req.ReviewID == "" {
		writeError(w, http.StatusBadRequest, "movie_id and review_id are required")
		return
	}
	res, err := s.client.LikeReview(r.Context(), req.MovieID, req.ReviewID)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}
