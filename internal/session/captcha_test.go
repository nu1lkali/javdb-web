package session

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nu1lkali/javdb-web/internal/captcha"
	"github.com/nu1lkali/javdb-web/internal/session/authstore"
	"github.com/nu1lkali/javdb-web/internal/storage/auth"
	javdb "github.com/nu1lkali/javdb-web/sdk"
)

// fakeRecognizer returns scripted answers so session tests never need the
// ONNX model or network access.
type fakeRecognizer struct {
	answers []string
	index   int
	calls   int
}

func (f *fakeRecognizer) Recognize(context.Context, []byte) (string, error) {
	f.calls++
	if len(f.answers) == 0 {
		return "abcde", nil
	}
	answer := f.answers[min(f.index, len(f.answers)-1)]
	f.index++
	return answer, nil
}

func (f *fakeRecognizer) Close() {}

func withFakeCaptcha(options *Options, rec *fakeRecognizer) *Options {
	options.captchaOpen = func(context.Context) (captcha.Recognizer, error) { return rec, nil }
	return options
}

// writeCaptcha serves one App login captcha challenge.
func writeCaptcha(w http.ResponseWriter, key string) {
	image := base64.StdEncoding.EncodeToString([]byte("GIF89a-fake-captcha"))
	fmt.Fprintf(w, `{"success":1,"data":{"captcha_type":"image","captcha_key":%q,"image":%q,"expires_in":120}}`, key, image)
}

// A rejected captcha answer fetches a fresh challenge and retries within the
// configured policy, so a single OCR miss does not abort auto-relogin.
func TestAutoReloginRetriesRejectedCaptcha(t *testing.T) {
	isolateHomeForAuth(t)
	t.Setenv("JAVDB_AUTO_RELOGIN", "true")
	var captchaCalls, sessionCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/devices":
			fmt.Fprint(w, `{"success":1,"data":{"device_id":"fixture-device","device_secret":"fixture-device-secret"}}`)
		case "/api/v1/auth/captcha":
			captchaCalls++
			writeCaptcha(w, fmt.Sprintf("challenge-%d", captchaCalls))
		case "/api/v1/sessions":
			sessionCalls++
			if sessionCalls == 1 {
				fmt.Fprint(w, `{"success":0,"action":"InvalidCaptcha","message":"验证码错误"}`)
				return
			}
			fmt.Fprint(w, `{"success":1,"data":{"token":"fresh-after-retry"}}`)
		default:
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	seedAuth(t, auth.Account{UserID: 1, Username: "u", Password: "pw", Token: "expired"})
	rec := &fakeRecognizer{answers: []string{"wrong", "abcde"}}
	options := withFakeCaptcha(&Options{Host: server.URL}, rec)
	var errb bytes.Buffer
	calls := 0
	err := WithRequiredAuth(options, &errb, func(c *Client) error {
		calls++
		if calls == 1 {
			return &javdb.AuthRequired{API: javdb.APIError{Action: "JWTVerificationError", Message: "Invalid Signature"}}
		}
		if c.Token() != "fresh-after-retry" {
			t.Fatalf("retried token = %q", c.Token())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithRequiredAuth error = %v", err)
	}
	if calls != 2 || rec.calls != 2 || captchaCalls != 2 || sessionCalls != 2 {
		t.Fatalf("calls=%d recognitions=%d captchas=%d sessions=%d", calls, rec.calls, captchaCalls, sessionCalls)
	}
	_, store, err := authstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	if acc, err := store.Default(); err != nil || acc.Token != "fresh-after-retry" {
		t.Fatalf("persisted account = %+v, %v", acc, err)
	}
}

// A non-captcha login error (wrong password / rate limit) stops immediately.
func TestAutoReloginStopsOnNonCaptchaError(t *testing.T) {
	isolateHomeForAuth(t)
	t.Setenv("JAVDB_AUTO_RELOGIN", "true")
	var captchaCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/devices":
			fmt.Fprint(w, `{"success":1,"data":{"device_id":"fixture-device","device_secret":"fixture-device-secret"}}`)
		case "/api/v1/auth/captcha":
			captchaCalls++
			writeCaptcha(w, "challenge-1")
		case "/api/v1/sessions":
			fmt.Fprint(w, `{"success":0,"action":"RateLimited","message":"too many attempts"}`)
		default:
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	seedAuth(t, auth.Account{UserID: 1, Username: "u", Password: "pw", Token: "expired"})
	options := withFakeCaptcha(&Options{Host: server.URL}, &fakeRecognizer{})
	var errb bytes.Buffer
	err := WithRequiredAuth(options, &errb, func(*Client) error {
		return &javdb.AuthRequired{API: javdb.APIError{Action: "JWTVerificationError", Message: "bad"}}
	})
	if err == nil || captchaCalls != 1 {
		t.Fatalf("err=%v captchaCalls=%d", err, captchaCalls)
	}
}

// In a long-running Web server the same account can expire more than once.
// Each successful request closes the recovery window, so a later expiry logs in
// again instead of staying stuck on a dead token (upstream CLI is one-shot).
func TestAutoReloginRepeatsAcrossExpiries(t *testing.T) {
	isolateHomeForAuth(t)
	t.Setenv("JAVDB_AUTO_RELOGIN", "true")
	var logins int
	var validToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/devices":
			fmt.Fprint(w, `{"success":1,"data":{"device_id":"fixture-device","device_secret":"fixture-device-secret"}}`)
		case "/api/v1/auth/captcha":
			writeCaptcha(w, "challenge")
		case "/api/v1/sessions":
			logins++
			validToken = fmt.Sprintf("fresh-%d", logins)
			fmt.Fprintf(w, `{"success":1,"data":{"token":%q}}`, validToken)
		case "/api/v2/search":
			if r.Header.Get("Authorization") != "Bearer "+validToken {
				fmt.Fprint(w, `{"success":0,"action":"JWTVerificationError","message":"expired"}`)
				return
			}
			fmt.Fprint(w, `{"success":1,"data":{"movies":[]}}`)
		default:
			http.Error(w, "unexpected", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	seedAuth(t, auth.Account{UserID: 1, Username: "u", Password: "pw", Token: "expired"})
	c, err := NewWithDefaultToken(withFakeCaptcha(&Options{Host: server.URL}, &fakeRecognizer{}))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if _, err := c.Search(context.Background(), "x", javdb.SearchOptions{}); err != nil {
			t.Fatalf("search %d: %v", i, err)
		}
		// Force the next request to fail as if the token expired again.
		validToken = "revoked"
	}
	if logins != 2 {
		t.Fatalf("logins=%d, want 2 relogins across two expiries", logins)
	}
}
