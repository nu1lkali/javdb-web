package web

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nu1lkali/javdb-web/internal/config/settings"
	"github.com/nu1lkali/javdb-web/internal/session"
	"github.com/nu1lkali/javdb-web/internal/session/authstore"
	"github.com/nu1lkali/javdb-web/internal/storage/auth"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

const defaultCaptchaLifetime = 120 * time.Second

// loginChallenge keeps the upstream captcha key and the exact route that
// issued it. The browser only sees the opaque id and the image bytes.
type loginChallenge struct {
	CaptchaKey  string
	Image       []byte
	ContentType string
	ExpiresAt   time.Time
	Runtime     settings.Runtime
	BaseURL     string
}

type loginChallengeStore struct {
	mu    sync.Mutex
	items map[string]loginChallenge
}

func newLoginChallengeStore() *loginChallengeStore {
	return &loginChallengeStore{items: make(map[string]loginChallenge)}
}

// save stores a challenge and returns an opaque id. Expired entries are
// dropped on every save so a busy UI cannot grow the map without bound.
func (s *loginChallengeStore) save(ch loginChallenge) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(raw[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for key, item := range s.items {
		if !now.Before(item.ExpiresAt) {
			delete(s.items, key)
		}
	}
	s.items[id] = ch
	return id, nil
}

// take consumes a challenge exactly once. A captcha answer cannot be replayed
// after a failed or successful login attempt, so the entry is always removed.
func (s *loginChallengeStore) take(id string) (loginChallenge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.items[id]
	if !ok {
		return loginChallenge{}, false
	}
	delete(s.items, id)
	if !time.Now().Before(ch.ExpiresAt) {
		return loginChallenge{}, false
	}
	return ch, true
}

func (s *Server) handleAuthCaptcha(w http.ResponseWriter, r *http.Request) {
	rt, baseURL, err := session.ResolveClient(s.options)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	c, err := session.NewWithRoute(s.options, rt, baseURL, "")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	challenge, err := c.FetchLoginCaptcha(r.Context())
	if err != nil {
		writeAPIError(w, err)
		return
	}
	lifetime := challenge.ExpiresIn
	if lifetime <= 0 {
		lifetime = defaultCaptchaLifetime
	}
	contentType := http.DetectContentType(challenge.Image)
	id, err := s.loginChallenges.save(loginChallenge{
		CaptchaKey:  challenge.Key,
		Image:       challenge.Image,
		ContentType: contentType,
		ExpiresAt:   time.Now().Add(lifetime),
		Runtime:     rt,
		BaseURL:     baseURL,
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"challenge_id": id,
		"image":        "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(challenge.Image),
		"expires_in":   int64(lifetime / time.Second),
	})
}

func (s *Server) handleAuthCaptchaLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChallengeID string `json:"challenge_id"`
		Username    string `json:"username"`
		Password    string `json:"password"`
		Captcha     string `json:"captcha"`
		Use         *bool  `json:"use"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	req.ChallengeID = strings.TrimSpace(req.ChallengeID)
	req.Username = strings.TrimSpace(req.Username)
	req.Captcha = strings.TrimSpace(req.Captcha)
	if req.ChallengeID == "" || req.Username == "" || req.Password == "" || req.Captcha == "" {
		writeError(w, http.StatusBadRequest, "challenge_id, username, password and captcha are required")
		return
	}
	ch, ok := s.loginChallenges.take(req.ChallengeID)
	if !ok {
		writeError(w, http.StatusConflict, "验证码已过期或不存在，请重新获取")
		return
	}
	c, err := session.NewWithRoute(s.options, ch.Runtime, ch.BaseURL, "")
	if err != nil {
		writeAPIError(w, err)
		return
	}
	token, err := c.LoginWithCaptcha(r.Context(), req.Username, req.Password, ch.CaptchaKey, req.Captcha)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	userID, name, err := c.ResolveUserID(r.Context())
	if err != nil {
		writeAPIError(w, err)
		return
	}
	if name == "" {
		name = req.Username
	}
	use := true
	if req.Use != nil {
		use = *req.Use
	}
	account := auth.Account{UserID: userID, Username: name, Password: req.Password, Token: token}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	if err := authstore.Update(func(store *auth.Store) error {
		store.Upsert(account, use)
		return nil
	}); err != nil {
		writeAPIError(w, err)
		return
	}
	if use {
		s.client.SwitchAccount(account)
	}
	s.rebuildPool()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "user_id": userID, "username": name, "rotation": s.pool.Len(),
	})
}

// captchaRequired reports the upstream UpgradeRequired action, which is what
// the JavDB app returns when password-only login is no longer accepted.
func captchaRequired(err error) bool {
	var apiErr *javdb.APIError
	return errors.As(err, &apiErr) && apiErr.Action == "UpgradeRequired"
}
