package web

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/nu1lkali/javdb-web/internal/session"
)

// handleCaptchaModelGet reports whether the local captcha OCR model and its
// shared ONNX Runtime are ready, plus any background install state.
func (s *Server) handleCaptchaModelGet(w http.ResponseWriter, r *http.Request) {
	status, err := session.CaptchaModelState(s.options)
	if err != nil {
		s.modelMu.Lock()
		installing, installErr := s.modelInstalling, s.modelError
		s.modelMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"installed": false, "runtime_installed": false,
			"installing": installing, "install_error": installErr,
			"error": err.Error(),
		})
		return
	}
	s.modelMu.Lock()
	installing, installErr := s.modelInstalling, s.modelError
	s.modelMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ref":               status.Ref,
		"adapter":           status.Adapter,
		"installed":         status.Installed,
		"runtime_installed": status.RuntimeInstalled,
		"ready":             status.Installed && status.RuntimeInstalled,
		"max_retries":       status.MaxRetries,
		"strategy":          status.Strategy,
		"installing":        installing,
		"install_error":     installErr,
	})
}

// handleCaptchaModelInstall starts downloading the trusted captcha model and
// ONNX Runtime in the background. Installing is idempotent; repeated clicks
// only report the in-flight job.
func (s *Server) handleCaptchaModelInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.modelMu.Lock()
	if s.modelInstalling {
		s.modelMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installing": true})
		return
	}
	s.modelInstalling = true
	s.modelError = ""
	s.modelMu.Unlock()

	go func() {
		note := func(level, message string) { s.logf(level, "%s", message) }
		_, err := session.InstallCaptchaModel(context.Background(), s.options, note)
		s.modelMu.Lock()
		s.modelInstalling = false
		if err != nil {
			s.modelError = err.Error()
		}
		s.modelMu.Unlock()
		if err != nil {
			s.logf("error", "验证码识别模型安装失败：%v", err)
		} else {
			s.logf("info", "验证码识别模型与运行库已就绪，令牌失效时可自动识别验证码重登")
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "installing": true})
}

// handleMagnetIndexList reports which crawl scopes have persisted magnet rows.
func (s *Server) handleMagnetIndexList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"scopes": s.magnetIndex.snapshot()})
}

// handleMagnetIndexClear drops persisted magnet rows for one scope, or all
// scopes when dimension is empty, so the next run fetches everything again.
func (s *Server) handleMagnetIndexClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dimension string `json:"dimension"`
		Scope     string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	removed := s.magnetIndex.clear(req.Dimension, req.Scope)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}
