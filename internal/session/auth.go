package session

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nu1lkali/javdb-web/internal/captcha"
	"github.com/nu1lkali/javdb-web/internal/i18n"
	"github.com/nu1lkali/javdb-web/internal/logging"
	"github.com/nu1lkali/javdb-web/internal/session/authstore"
	"github.com/nu1lkali/javdb-web/internal/storage/auth"
	javdb "github.com/nu1lkali/javdb-web/sdk"
	sdkdevice "github.com/nu1lkali/javdb-web/sdk/device"
)

// Options owns flags and the authentication state of one CLI invocation.
type Options struct {
	Logger *slog.Logger
	Proxy  string
	Host   string
	// CaptchaLogin optionally overrides the built-in captcha OCR relogin.
	CaptchaLogin func(ctx context.Context, username, password string) (string, error)
	// AuthNotice receives key auth lifecycle notices (the Web UI forwards them
	// to its live log panel). When nil, notices go to Logger.
	AuthNotice func(level, message string)
	// captchaOpen lets tests inject a fake OCR recognizer.
	captchaOpen func(ctx context.Context) (captcha.Recognizer, error)
	mu          sync.Mutex
	state       *authState
}

// authNotice forwards one lifecycle notice to the configured sink.
func (o *Options) authNotice(level, message string) {
	if o == nil {
		return
	}
	if o.AuthNotice != nil {
		o.AuthNotice(level, message)
		return
	}
	if o.Logger == nil {
		return
	}
	switch level {
	case "warn":
		o.Logger.Warn(message)
	case "error":
		o.Logger.Error(message)
	default:
		o.Logger.Info(message)
	}
}

type authState struct {
	logger    *slog.Logger
	mu        sync.Mutex
	account   auth.Account
	store     *auth.Store
	file      *auth.FileStore
	auto      *atomic.Bool
	newClient func() (*Client, error)
	// pending is the in-flight recovery attempt. Each attempt owns its own
	// done channel, so switching accounts never nils out a channel that a
	// running attempt is about to close.
	pending *refreshCall
	// gen advances on every account switch. A recovery that started under an
	// older generation must not publish its token/state over the new account.
	gen         uint64
	recovered   bool
	lastRefresh time.Time
	token       string
	options   *Options
	// captchaLogin 可覆盖内置的验证码 OCR 自动重登。
	captchaLogin func(context.Context, string, string) (string, error)
	captchaOpen  func(context.Context) (captcha.Recognizer, error)
	notice       func(level, message string)
}

// refreshCall carries one recovery attempt's completion signal and result.
type refreshCall struct {
	done chan struct{}
	err  error
}

// Client adds the CLI authentication lifecycle to the public SDK client.
// Network operations still use the public SDK; each rejected operation is replayed once.
type Client struct {
	*javdb.Client
	state *authState
	proxy string
	// route is the resolved host/proxy identity, reused by sibling clients so a
	// second account does not trigger another auto host probe.
	route route
	// deviceStore 是共享的设备凭据存储；sibling 客户端必须复用，否则每个账号会各自登记新设备。
	deviceStore sdkdevice.Store
}

// AccountUserID returns the id of the account the client is currently acting as,
// or 0 when no account is selected. The Web UI uses it to keep exports from
// different accounts apart.
func (c *Client) AccountUserID() int64 {
	if c.state == nil {
		return 0
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	return c.state.account.UserID
}

// LoginError keeps the user action separate from the complete upstream cause.
type LoginError struct {
	Key   string
	Cause error
}

func (e *LoginError) MessageKey() string { return e.Key }
func (e *LoginError) Error() string {
	if e.Cause != nil {
		return i18n.T(e.Key) + " " + e.Cause.Error()
	}
	return i18n.T(e.Key)
}
func (e *LoginError) Unwrap() error { return e.Cause }

func (o *Options) accountState() (*authState, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.state != nil {
		return o.state, nil
	}
	file, store, err := authstore.Open()
	if err != nil {
		return nil, err
	}
	account, err := store.Default()
	if err != nil && !errors.Is(err, auth.ErrNotFound) {
		return nil, err
	}
	rt, err := resolveRuntime(o)
	if err != nil {
		return nil, err
	}
	logger := o.Logger
	if logger == nil {
		logger, _ = logging.New(io.Discard, "info", "text")
	}
	auto := new(atomic.Bool)
	auto.Store(rt.AutoRelogin)
	o.state = &authState{
		logger: logger, account: account, file: file, store: store,
		auto: auto, token: account.Token,
		newClient: func() (*Client, error) { return New(o, "") },
		options:   o, captchaLogin: o.CaptchaLogin, captchaOpen: o.captchaOpen,
		notice: o.authNotice,
	}
	return o.state, nil
}

// NewWithDefaultToken builds a client using the default account of this invocation.
func NewWithDefaultToken(options *Options) (*Client, error) {
	state, err := options.accountState()
	if err != nil {
		return nil, err
	}
	state.mu.Lock()
	token := state.token
	state.mu.Unlock()
	c, err := New(options, token)
	if err != nil {
		return nil, err
	}
	c.state = state
	return c, nil
}

// SetAutoRelogin applies a config change to the running client so the new
// policy takes effect without restarting the process.
func (c *Client) SetAutoRelogin(auto bool) {
	if c.state == nil {
		return
	}
	if c.state.auto != nil {
		c.state.auto.Store(auto)
	}
}

// SwitchAccount repoints the client at another stored account. Without this the
// auth state keeps the account captured at startup, so a later automatic
// re-login would refresh the old account's credentials and send requests as the
// wrong user. It also clears the one-shot recovery flag so the newly selected
// account can perform its own re-login if its token is rejected.
func (c *Client) SwitchAccount(account auth.Account) {
	if c.state == nil {
		c.SetToken(account.Token)
		return
	}
	c.state.mu.Lock()
	c.state.account = account
	c.state.token = account.Token
	c.state.recovered = false
	// Bump the generation instead of touching the running attempt: a recovery
	// that already started must still be able to close its own channel and
	// wake its waiters, it just must not overwrite the new account's state.
	c.state.gen++
	c.state.pending = nil
	c.state.mu.Unlock()
	c.SetToken(account.Token)
}

// ForAccount builds a sibling client that acts as another stored account. It
// shares the resolved route, logger and token store, but keeps its own token,
// recovery state and generation counter, so two accounts can refresh
// independently. Used by Pool to rotate public reads.
func (c *Client) ForAccount(account auth.Account) (*Client, error) {
	sib, err := c.sibling(account.Token)
	if err != nil {
		return nil, err
	}
	if c.state == nil {
		return sib, nil
	}
	c.state.mu.Lock()
	logger, store, file := c.state.logger, c.state.store, c.state.file
	auto, newClient := c.state.auto, c.state.newClient
	options, captchaLogin, captchaOpen, notice := c.state.options, c.state.captchaLogin, c.state.captchaOpen, c.state.notice
	c.state.mu.Unlock()
	sib.state = &authState{
		logger: logger, account: account, store: store, file: file,
		auto: auto, newClient: newClient, token: account.Token,
		options: options, captchaLogin: captchaLogin, captchaOpen: captchaOpen, notice: notice,
	}
	return sib, nil
}

func (c *Client) requireAccount() error {
	if c.Token() == "" {
		return &LoginError{Key: "auth.required"}
	}
	return nil
}

// recoveryCooldown keeps a rejected fresh token from triggering a relogin on
// every request (which would hammer login and OCR). After a rejected recovery,
// another attempt is allowed once the cooldown passes.
const recoveryCooldown = 15 * time.Second

func (c *Client) execute(ctx context.Context, fn func() error) error {
	if c.state != nil {
		c.state.mu.Lock()
		current := c.state.token
		c.state.mu.Unlock()
		if current != "" {
			c.SetToken(current)
		}
	}
	token := c.Token()
	err := fn()
	if err == nil {
		// A successful request ends the recovery window: the next expiry, even
		// minutes later in a long-running Web crawl, can relogin again.
		if c.state != nil {
			c.state.mu.Lock()
			c.state.recovered = false
			c.state.mu.Unlock()
		}
		return nil
	}
	var presented *LoginError
	if errors.As(err, &presented) {
		return err
	}
	var rejected *javdb.AuthRequired
	if !errors.As(err, &rejected) {
		return err
	}
	if token == "" {
		return &LoginError{Key: "auth.required", Cause: err}
	}
	recovered, cooling := false, false
	if c.state != nil {
		c.state.mu.Lock()
		recovered = c.state.recovered
		cooling = recovered && !c.state.lastRefresh.IsZero() && time.Since(c.state.lastRefresh) < recoveryCooldown
		c.state.mu.Unlock()
	}
	if c.state == nil || c.state.auto == nil || !c.state.auto.Load() || cooling {
		return &LoginError{Key: "auth.invalid", Cause: err}
	}
	if c.state.account.Password == "" {
		return &LoginError{Key: "auth.no_password", Cause: err}
	}
	if refreshErr := c.refresh(ctx); refreshErr != nil {
		return &LoginError{Key: "auth.retry_failed", Cause: errors.Join(err, refreshErr)}
	}
	c.state.mu.Lock()
	fresh := c.state.token
	c.state.mu.Unlock()
	c.SetToken(fresh)
	if retryErr := fn(); retryErr != nil {
		if errors.As(retryErr, &rejected) {
			return &LoginError{Key: "auth.invalid", Cause: retryErr}
		}
		return retryErr
	}
	if c.state != nil {
		c.state.mu.Lock()
		c.state.recovered = false
		c.state.mu.Unlock()
	}
	return nil
}

func (c *Client) refresh(ctx context.Context) error {
	s := c.state
	s.mu.Lock()
	if p := s.pending; p != nil {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
		}
		// Reading the result after <-p.done is ordered by the channel close.
		return p.err
	}
	p := &refreshCall{done: make(chan struct{})}
	s.pending = p
	s.lastRefresh = time.Now()
	gen := s.gen
	account := s.account
	s.mu.Unlock()
	// Login uses a separate client, so no shared request observes a transient empty token.
	// The login client reuses this client's resolved route and device store, so
	// a challenge and its answer always go through the same host/device.
	token, err := c.loginWithCaptchaOCRForClient(ctx, account.Username, account.Password)
	if err == nil {
		err = s.persistToken(account.UserID, token)
	}
	// Publish the result only if the account did not change meanwhile. The
	// channel is closed either way, so waiters of an abandoned attempt still
	// wake up instead of hanging forever.
	s.mu.Lock()
	if s.gen == gen {
		if err == nil {
			s.token = token
			s.recovered = true
		}
	}
	if s.pending == p {
		s.pending = nil
	}
	s.mu.Unlock()
	p.err = err
	close(p.done)
	return err
}

// persistToken writes the refreshed token back to auth.json. It deliberately
// re-reads the file instead of reusing the store snapshot captured at startup:
// accounts added, removed or re-defaulted since then are preserved, and a token
// for an account that no longer exists fails instead of resurrecting stale
// state.
func (s *authState) persistToken(userID int64, token string) error {
	if s.file == nil {
		return auth.ErrNotFound
	}
	var updated *auth.Store
	err := authstore.Update(func(store *auth.Store) error {
		if err := store.UpdateToken(userID, token); err != nil {
			return err
		}
		updated = store
		return nil
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.store = updated
	s.mu.Unlock()
	return nil
}

// WithRequiredAuth performs the local account check before the operation.
func WithRequiredAuth(options *Options, errOut io.Writer, fn func(*Client) error) error {
	if options.Logger == nil && errOut != nil {
		options.Logger, _ = logging.New(errOut, "info", "text")
	}
	c, err := NewRequired(options)
	if err != nil {
		return err
	}
	return c.execute(context.Background(), func() error { return fn(c) })
}

// WithOptionalAuth permits anonymous requests and honors explicit auto-relogin.
func WithOptionalAuth(options *Options, errOut io.Writer, fn func(*Client) error) error {
	if options.Logger == nil && errOut != nil {
		options.Logger, _ = logging.New(errOut, "info", "text")
	}
	c, err := NewWithDefaultToken(options)
	if err != nil {
		return err
	}
	return c.execute(context.Background(), func() error { return fn(c) })
}

// NewRequired checks local credentials before network route selection.
func NewRequired(options *Options) (*Client, error) {
	state, err := options.accountState()
	if err != nil {
		return nil, err
	}
	if state.account.Token == "" {
		return nil, &LoginError{Key: "auth.required"}
	}
	return NewWithDefaultToken(options)
}
