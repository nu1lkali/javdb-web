package web

import (
	"encoding/json"
	"net/http"
	"strings"
)

// handleCrawlDimensions exposes the dimension registry so the UI can build the
// collection form from data instead of a hand-maintained copy that drifts.
func (s *Server) handleCrawlDimensions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"dimensions": crawlDimensionViews(),
		"defaults": map[string]any{
			"page_size":   crawlPageSize,
			"max_pages":   crawlDefaultMaxPages,
			"incremental": false,
		},
	})
}

// handleCrawlState reports what each scope has already collected, which is what
// makes an incremental run's "跳过 N" number meaningful.
func (s *Server) handleCrawlState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"scopes": nonNil(s.crawlState.snapshot())})
}

// handleCrawlReset forgets collected IDs so the next run can see them again.
// Body: {dimension, scope}; both empty clears everything.
func (s *Server) handleCrawlReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dimension string `json:"dimension"`
		Scope     string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	n := s.crawlState.reset(strings.TrimSpace(req.Dimension), strings.TrimSpace(req.Scope))
	s.logf("warn", "清理采集增量记录：%d 个范围", n)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": n})
}
