package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nu1lkali/javdb-web/internal/captcha"
	"github.com/nu1lkali/javdb-web/internal/config/paths"
	"github.com/nu1lkali/javdb-web/internal/config/settings"
	"github.com/nu1lkali/javdb-web/internal/i18n"
	"github.com/nu1lkali/javdb-web/internal/models"
	"github.com/nu1lkali/javdb-web/internal/retry"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

// errRecognize marks a local OCR failure (not an upstream rejection), so the
// retry loop fetches a fresh challenge instead of aborting a long relogin.
var errRecognize = errors.New("captcha recognition failed")

// captchaLoginGate serializes OCR logins: ONNX Runtime loading is heavy and
// concurrent logins would waste model downloads or fight over the native engine.
var captchaLoginGate = make(chan struct{}, 1)

// captchaRejected reports whether the upstream explicitly rejected the captcha
// answer, which is the only business error worth another challenge. Anything
// else (bad password, rate limit, network) stops immediately.
func captchaRejected(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errRecognize) {
		return true
	}
	var apiErr *javdb.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Action {
		case "InvalidCaptcha", "CaptchaInvalid", "CaptchaExpired":
			return true
		case "", "BadRequest", "ValidationError":
			msg := apiErr.Message
			for _, needle := range []string{"验证码错误", "驗證碼錯誤", "invalid captcha", "incorrect captcha"} {
				if len(msg) >= len(needle) && containsFold(msg, needle) {
					return true
				}
			}
		}
	}
	return false
}

func containsFold(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := 0; j < len(needle); j++ {
			a, b := haystack[i+j], needle[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// captchaConfig loads the on-disk settings needed by OCR login: the retry
// policy and the model binding. It never triggers route selection.
func captchaConfig(options *Options) (settings.Settings, string, error) {
	path, err := paths.ConfigPath()
	if err != nil {
		return settings.Settings{}, "", err
	}
	cfg, err := settings.LoadFile(path)
	if err != nil {
		return settings.Settings{}, "", err
	}
	proxy, err := settings.ResolveProxy(cfg, options.Proxy)
	if err != nil {
		return settings.Settings{}, "", err
	}
	return cfg, proxy, nil
}

// ModelResources 只解析本机模型设置与下载代理，避免触发 JavDB 选线或账号读取。
func ModelResources(options *Options) (*models.Manager, settings.Settings, error) {
	cfg, proxy, err := captchaConfig(options)
	if err != nil {
		return nil, settings.Settings{}, err
	}
	root, err := paths.Dir()
	if err != nil {
		return nil, settings.Settings{}, err
	}
	manager, err := models.New(root, proxy)
	return manager, cfg, err
}

// CaptchaModelStatus is the local install state of the login captcha model.
type CaptchaModelStatus struct {
	Ref              string `json:"ref"`
	Adapter          string `json:"adapter"`
	Installed        bool   `json:"installed"`
	RuntimeInstalled bool   `json:"runtime_installed"`
	Path             string `json:"path"`
	RuntimePath      string `json:"runtime_path"`
	Selected         bool   `json:"selected"`
	MaxRetries       int    `json:"max_retries"`
	Strategy         string `json:"strategy"`
}

// CaptchaModelState inspects the configured captcha model without downloading.
func CaptchaModelState(options *Options) (CaptchaModelStatus, error) {
	manager, cfg, err := ModelResources(options)
	if err != nil {
		return CaptchaModelStatus{}, err
	}
	defer manager.Close()
	spec, err := models.Selected(cfg.Models.Use, models.CaptchaPurpose)
	if err != nil {
		return CaptchaModelStatus{}, err
	}
	state, err := manager.Inspect(spec.Ref())
	if err != nil {
		return CaptchaModelStatus{}, err
	}
	return CaptchaModelStatus{
		Ref: spec.Ref(), Adapter: spec.Adapter,
		Installed: state.Installed, RuntimeInstalled: state.RuntimeInstalled,
		Path: state.Path, RuntimePath: state.RuntimePath, Selected: spec.Ref() == models.DefaultCaptcha,
		MaxRetries: cfg.Captcha.Retry.MaxRetries, Strategy: cfg.Captcha.Retry.Strategy,
	}, nil
}

// InstallCaptchaModel downloads the configured model and its shared runtime.
// Existing complete files are kept as-is, so calling it again is safe.
func InstallCaptchaModel(ctx context.Context, options *Options, note func(level, msg string)) (CaptchaModelStatus, error) {
	manager, cfg, err := ModelResources(options)
	if err != nil {
		return CaptchaModelStatus{}, err
	}
	defer manager.Close()
	spec, err := models.Selected(cfg.Models.Use, models.CaptchaPurpose)
	if err != nil {
		return CaptchaModelStatus{}, err
	}
	if note != nil {
		note("info", fmt.Sprintf(i18n.T("auth.captcha_installing"), spec.Ref()))
	}
	state, err := manager.Install(ctx, spec.Ref())
	if err != nil {
		return CaptchaModelStatus{}, err
	}
	return CaptchaModelStatus{
		Ref: spec.Ref(), Adapter: spec.Adapter,
		Installed: state.Installed, RuntimeInstalled: state.RuntimeInstalled,
		Path: state.Path, RuntimePath: state.RuntimePath, Selected: spec.Ref() == models.DefaultCaptcha,
		MaxRetries: cfg.Captcha.Retry.MaxRetries, Strategy: cfg.Captcha.Retry.Strategy,
	}, nil
}

// defaultCaptchaOpener lazily installs and opens the local OCR recognizer.
func defaultCaptchaOpener(options *Options, note func(level, msg string)) func(context.Context) (captcha.Recognizer, error) {
	return func(ctx context.Context) (captcha.Recognizer, error) {
		manager, cfg, err := ModelResources(options)
		if err != nil {
			return nil, err
		}
		defer manager.Close()
		spec, err := models.Selected(cfg.Models.Use, models.CaptchaPurpose)
		if err != nil {
			return nil, err
		}
		state, err := manager.Inspect(spec.Ref())
		if err != nil {
			return nil, err
		}
		if !state.Installed || !state.RuntimeInstalled {
			if note != nil {
				note("info", fmt.Sprintf(i18n.T("auth.captcha_installing"), spec.Ref()))
			}
			state, err = manager.Install(ctx, spec.Ref())
			if err != nil {
				return nil, fmt.Errorf("install captcha model: %w", err)
			}
		}
		return captcha.Open(ctx, state)
	}
}

// loginWithCaptchaOCR solves the App login captcha locally and retries with a
// fresh challenge when OCR misses or upstream rejects the answer. The same
// client (route, proxy, device) issues the challenge and submits the answer.
func loginWithCaptchaOCR(
	ctx context.Context,
	login *Client,
	policy retry.Policy,
	open func(context.Context) (captcha.Recognizer, error),
	username, password string,
	note func(level, msg string),
) (string, error) {
	select {
	case captchaLoginGate <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-captchaLoginGate }()

	if note != nil {
		note("info", i18n.T("auth.captcha_relogin"))
	}
	recognizer, err := open(ctx)
	if err != nil {
		return "", fmt.Errorf("open captcha recognizer: %w", err)
	}
	defer recognizer.Close()

	var token string
	operation := func() error {
		challenge, err := login.FetchLoginCaptcha(ctx)
		if err != nil {
			return err
		}
		answer, err := recognizer.Recognize(ctx, challenge.Image)
		if err != nil {
			return fmt.Errorf("%w: %v", errRecognize, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err = login.LoginWithCaptcha(ctx, username, password, challenge.Key, answer)
		return err
	}
	retryable := func(err error) bool {
		return ctx.Err() == nil && captchaRejected(err)
	}
	before := func(n int, delay time.Duration) error {
		if note != nil {
			note("warn", fmt.Sprintf(i18n.T("auth.captcha_retry"), delay, n, policy.MaxRetries))
		}
		return nil
	}
	if err := retry.Do(ctx, policy, operation, retryable, before); err != nil {
		return "", err
	}
	return token, nil
}

// loginWithCaptchaOCRForClient runs the configured or built-in OCR relogin for
// one stored account. The login client reuses this client's resolved route.
func (c *Client) loginWithCaptchaOCRForClient(ctx context.Context, username, password string) (string, error) {
	var open func(context.Context) (captcha.Recognizer, error)
	var note func(level, msg string)
	options := &Options{}
	if c.state != nil {
		if custom := c.state.captchaLogin; custom != nil {
			return custom(ctx, username, password)
		}
		if c.state.options != nil {
			options = c.state.options
		}
		open = c.state.captchaOpen
		note = c.state.notice
	}
	cfg, _, err := captchaConfig(options)
	if err != nil {
		return "", err
	}
	policy, err := cfg.Captcha.Retry.Policy()
	if err != nil {
		return "", err
	}
	if open == nil {
		open = defaultCaptchaOpener(options, note)
	}
	login, err := c.sibling("")
	if err != nil {
		return "", err
	}
	return loginWithCaptchaOCR(ctx, login, policy, open, username, password, note)
}

// LoginWithCaptchaOCR logs in with a fresh captcha challenge solved locally,
// using the route resolved from options. It is used by the Web account check
// where no live authenticated client exists yet.
func LoginWithCaptchaOCR(ctx context.Context, options *Options, username, password string) (string, error) {
	if options == nil {
		options = &Options{}
	}
	if options.CaptchaLogin != nil {
		return options.CaptchaLogin(ctx, username, password)
	}
	client, err := New(options, "")
	if err != nil {
		return "", err
	}
	cfg, _, err := captchaConfig(options)
	if err != nil {
		return "", err
	}
	policy, err := cfg.Captcha.Retry.Policy()
	if err != nil {
		return "", err
	}
	open := options.captchaOpen
	if open == nil {
		open = defaultCaptchaOpener(options, options.authNotice)
	}
	return loginWithCaptchaOCR(ctx, client, policy, open, username, password, options.authNotice)
}
