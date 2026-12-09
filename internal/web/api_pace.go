package web

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// handlePaceGet reports the window batch tasks are using right now. The UI reads
// it on load so a second browser tab shows the same cadence as the first.
func (s *Server) handlePaceGet(w http.ResponseWriter, r *http.Request) {
	cur := s.currentPace()
	writeJSON(w, http.StatusOK, map[string]any{
		"min_ms": cur.Min.Milliseconds(),
		"max_ms": cur.Max.Milliseconds(),
	})
}

// handlePaceSet installs a new window. Workers read the window before every
// wait, so a change lands on the next request of a running task instead of
// waiting for the task to end.
func (s *Server) handlePaceSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MinMs int64 `json:"min_ms"`
		MaxMs int64 `json:"max_ms"`
		// delay_* aliases keep the endpoint compatible with the task params the
		// form already sends.
		DelayMinMs int64 `json:"delay_min_ms"`
		DelayMaxMs int64 `json:"delay_max_ms"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	minMs, maxMs := req.MinMs, req.MaxMs
	if minMs == 0 && req.DelayMinMs != 0 {
		minMs = req.DelayMinMs
	}
	if maxMs == 0 && req.DelayMaxMs != 0 {
		maxMs = req.DelayMaxMs
	}
	minD, maxD := resolveDelayRange(map[string]string{
		"delay_min_ms": strconv.FormatInt(minMs, 10),
		"delay_max_ms": strconv.FormatInt(maxMs, 10),
	})
	cur := s.setPace(minD, maxD)
	writeJSON(w, http.StatusOK, map[string]any{
		"min_ms": cur.Min.Milliseconds(),
		"max_ms": cur.Max.Milliseconds(),
	})
}
