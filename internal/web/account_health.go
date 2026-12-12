package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nu1lkali/javdb-web/internal/session/authstore"
	"github.com/nu1lkali/javdb-web/internal/storage/auth"
)

// Account health states. "untested" is deliberately distinct from "invalid":
// only an actual upstream check can call a token dead, otherwise a fresh login
// would show up as broken before it was ever used.
const (
	accountValid    = "valid"
	accountInvalid  = "invalid"
	accountUntested = "untested"
	accountChecking = "checking"
	accountRelogged = "relogged"
)

// accountHealth is the last known state of one stored account.
type accountHealth struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
}

type accountHealthStore struct {
	mu sync.Mutex
	m  map[int64]accountHealth
}

func newAccountHealthStore() *accountHealthStore {
	return &accountHealthStore{m: map[int64]accountHealth{}}
}

func (h *accountHealthStore) set(e accountHealth) {
	h.mu.Lock()
	h.m[e.UserID] = e
	h.mu.Unlock()
}

func (h *accountHealthStore) get(id int64) (accountHealth, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.m[id]
	return v, ok
}

// list returns every recorded state, so the UI can merge it with the account
// list rather than keeping a second copy of the accounts.
func (h *accountHealthStore) list() map[int64]accountHealth {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[int64]accountHealth, len(h.m))
	for k, v := range h.m {
		out[k] = v
	}
	return out
}

// prune drops entries for accounts that no longer exist, so a removed account
// cannot linger as a red badge forever.
func (h *accountHealthStore) prune(existing map[int64]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range h.m {
		if !existing[id] {
			delete(h.m, id)
		}
	}
}

// accountCheckInterval is the gap between two accounts during a batch check.
// Verifying a token is still an upstream request; checking ten accounts at once
// would look exactly like the traffic the rotation exists to avoid.
const accountCheckInterval = 1200 * time.Millisecond

// handleAuthCheckAll verifies every stored account and reports which ones are
// usable. A token upstream rejects is retried once with the stored password when
// one is available, which turns a dead session into a working one without the
// user re-entering anything.
func (s *Server) handleAuthCheckAll(w http.ResponseWriter, r *http.Request) {
	// One batch at a time: two concurrent sweeps would double the request rate
	// and could overwrite each other's results mid-flight.
	s.checkMu.Lock()
	defer s.checkMu.Unlock()

	_, store, err := authstore.Open()
	if err != nil {
		writeAPIError(w, err)
		return
	}
	accounts := append([]auth.Account(nil), store.Accounts...)
	if len(accounts) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"accounts": []accountHealth{}, "summary": map[string]int{}})
		return
	}
	s.logf("info", "开始批量检测 %d 个账号", len(accounts))

	existing := make(map[int64]bool, len(accounts))
	for _, a := range accounts {
		existing[a.UserID] = true
	}
	s.accountHealth.prune(existing)

	out := make([]accountHealth, 0, len(accounts))
	summary := map[string]int{accountValid: 0, accountInvalid: 0, accountRelogged: 0}
	for i, acc := range accounts {
		if i > 0 {
			select {
			case <-time.After(accountCheckInterval):
			case <-r.Context().Done():
				writeJSON(w, http.StatusOK, map[string]any{"accounts": out, "summary": summary, "canceled": true})
				return
			}
		}
		h := s.checkOneAccount(r.Context(), acc)
		s.accountHealth.set(h)
		out = append(out, h)
		switch h.State {
		case accountValid:
			summary[accountValid]++
		case accountRelogged:
			summary[accountRelogged]++
		default:
			summary[accountInvalid]++
		}
	}
	// A rotated token means the pool must be rebuilt, otherwise the dead client
	// would keep its turn until the cooldown expired.
	s.rebuildPool()
	s.logf("info", "批量检测完成：有效 %d · 重新登录 %d · 无效 %d",
		summary[accountValid], summary[accountRelogged], summary[accountInvalid])
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out, "summary": summary})
}

// handleAuthCheckOne checks a single account by user id.
func (s *Server) handleAuthCheckOne(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID int64 `json:"user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UserID == 0 {
		writeError(w, http.StatusBadRequest, "user_id is required")
		return
	}
	_, store, err := authstore.Open()
	if err != nil {
		writeAPIError(w, err)
		return
	}
	acc, err := store.Get(req.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "账号不存在")
		return
	}
	// Mark as checking first so the UI can show a spinner even when the check
	// takes a few seconds.
	s.accountHealth.set(accountHealth{UserID: acc.UserID, Username: acc.Username, State: accountChecking})
	h := s.checkOneAccount(r.Context(), acc)
	s.accountHealth.set(h)
	if h.State == accountRelogged {
		s.rebuildPool()
	}
	writeJSON(w, http.StatusOK, h)
}

// checkOneAccount verifies one token, and tries a password re-login when the
// token is rejected. The token written back is persisted so the running server
// and the next start agree on it.
func (s *Server) checkOneAccount(ctx context.Context, acc auth.Account) accountHealth {
	h := accountHealth{UserID: acc.UserID, Username: acc.Username, CheckedAt: time.Now().Format(time.RFC3339)}
	if acc.Token == "" {
		h.State = accountInvalid
		h.Error = "没有令牌"
		return h
	}
	c, err := s.client.ForAccount(acc)
	if err != nil {
		h.State = accountInvalid
		h.Error = "客户端初始化失败：" + err.Error()
		return h
	}
	if err := c.CheckAuth(ctx); err == nil {
		h.State = accountValid
		return h
	} else {
		h.State = accountInvalid
		h.Error = err.Error()
	}
	// A rejected token is worth one recovery attempt when the password is
	// stored: that is the whole point of keeping it.
	if strings.TrimSpace(acc.Password) == "" {
		s.logf("warn", "账号 %s 检测无效且无密码可重登：%s", acc.Username, h.Error)
		return h
	}
	token, err := s.relogin(ctx, acc.Username, acc.Password)
	if err != nil {
		h.Error = "令牌失效，重新登录失败：" + err.Error()
		s.logf("warn", "账号 %s 重新登录失败：%v", acc.Username, err)
		return h
	}
	h.State = accountRelogged
	h.Error = ""
	acc.Token = token
	// Verify the fresh token here rather than on the next page request: a bad
	// login result should surface as a failed check, not as a broken crawl.
	if c2, err2 := s.client.ForAccount(acc); err2 == nil {
		if err3 := c2.CheckAuth(ctx); err3 != nil {
			h.State = accountInvalid
			h.Error = "重新登录后仍无效：" + err3.Error()
		}
	}
	s.logf("info", "账号 %s 令牌已刷新", acc.Username)
	return h
}

// relogin performs a password login and returns the fresh token. The account
// store is updated by the caller under authMu, because auth.json is a
// read-modify-write snapshot.
func (s *Server) relogin(ctx context.Context, username, password string) (string, error) {
	c, err := sessionNew(s.options, "")
	if err != nil {
		return "", err
	}
	token, err := c.Login(ctx, username, password)
	if err != nil {
		if captchaRequired(err) {
			return "", fmt.Errorf("服务端要求验证码登录，请在账号弹窗重新登录：%w", err)
		}
		return "", err
	}
	userID, name, err := c.ResolveUserID(ctx)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = username
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	err = authstore.Update(func(store *auth.Store) error {
		store.Upsert(auth.Account{UserID: userID, Username: name, Password: password, Token: token}, false)
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// handleAuthAccounts now includes the last check result, so the account list can
// show a state badge without a second request.
func (s *Server) handleAuthAccounts(w http.ResponseWriter, r *http.Request) {
	_, store, err := authstore.Open()
	if err != nil {
		writeAPIError(w, err)
		return
	}
	health := s.accountHealth.list()
	type account struct {
		UserID    int64  `json:"user_id"`
		Username  string `json:"username"`
		IsDefault bool   `json:"is_default"`
		HasToken  bool   `json:"has_token"`
		State     string `json:"state"`
		Error     string `json:"error,omitempty"`
		CheckedAt string `json:"checked_at,omitempty"`
	}
	accounts := make([]account, 0, len(store.Accounts))
	summary := map[string]int{}
	for _, a := range store.Accounts {
		item := account{
			UserID: a.UserID, Username: a.Username,
			IsDefault: a.UserID == store.DefaultUserID, HasToken: a.Token != "",
			State: accountUntested,
		}
		if h, ok := health[a.UserID]; ok && h.State != accountChecking {
			item.State, item.Error, item.CheckedAt = h.State, h.Error, h.CheckedAt
		}
		if !item.HasToken {
			item.State = accountInvalid
			item.Error = "没有令牌"
		}
		switch item.State {
		case accountValid, accountRelogged:
			summary["valid"]++
		case accountInvalid:
			summary["invalid"]++
		default:
			summary["untested"]++
		}
		accounts = append(accounts, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": accounts,
		"rotation": s.pool.Len(),
		"summary":  summary,
		"total":    len(accounts),
	})
}

// activeAccountHealthLabel is used in the banner text: it names the accounts that
// currently cannot serve requests instead of making the user hunt for them.
func activeAccountHealthLabel(accounts []accountHealth) string {
	bad := make([]string, 0, len(accounts))
	for _, a := range accounts {
		if a.State == accountInvalid {
			name := a.Username
			if name == "" {
				name = fmt.Sprintf("#%d", a.UserID)
			}
			bad = append(bad, name)
		}
	}
	return strings.Join(bad, "、")
}
