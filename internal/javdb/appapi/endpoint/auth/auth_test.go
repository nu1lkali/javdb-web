package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/client"
)

func TestCaptchaLoginProtocol(t *testing.T) {
	image := []byte("GIF89a-fake-captcha")
	captchaCalls := 0
	sessionCalls := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/captcha":
			captchaCalls++
			if r.Method != http.MethodPost {
				t.Errorf("captcha method = %s, want POST", r.Method)
			}
			data := fmt.Sprintf(`{"success":1,"data":{"captcha_type":"image","captcha_key":"key-1","image":%q,"expires_in":120}}`, base64.StdEncoding.EncodeToString(image))
			_, _ = w.Write([]byte(data))
		case "/api/v1/sessions":
			sessionCalls++
			if r.Method != http.MethodPost {
				t.Errorf("session method = %s, want POST", r.Method)
			}
			if ct := r.Header.Get("content-type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
				t.Errorf("content-type = %q, want form-urlencoded", ct)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
				return
			}
			want := map[string]string{
				"username":    "user",
				"password":    "pass",
				"captcha_key": "key-1",
				"captcha":     "a1b2",
			}
			for key, value := range want {
				if got := r.FormValue(key); got != value {
					t.Errorf("form %s = %q, want %q", key, got, value)
				}
			}
			// X-JD v2 登录请求必须携带四个签名头，并移除 multipart 专属字段。
			for _, header := range []string{"x-jd-device", "x-jd-ts", "x-jd-nonce", "x-jd-sign"} {
				if r.Header.Get(header) == "" {
					t.Errorf("missing signature header %q", header)
				}
			}
			if r.Header.Get("x-jd-key") != "" {
				t.Errorf("login must use x-jd-device, not x-jd-key")
			}
			if r.FormValue("app_version") == "official" {
				t.Errorf("login must not send override app_version")
			}
			_, _ = w.Write([]byte(`{"success":1,"data":{"token":"fresh-token"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := client.New(client.Options{
		Host: srv.URL, Lang: "en",
		DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := NewAuth(c)

	challenge, err := endpoint.FetchLoginCaptcha(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if challenge.Type != "image" || challenge.Key != "key-1" {
		t.Fatalf("challenge = %+v", challenge)
	}
	if !bytes.Equal(challenge.Image, image) {
		t.Fatalf("challenge image = %q, want %q", challenge.Image, image)
	}
	if challenge.ExpiresIn != 120*time.Second {
		t.Fatalf("expires in = %s, want 120s", challenge.ExpiresIn)
	}

	token, err := endpoint.LoginWithCaptcha(context.Background(), "user", "pass", challenge.Key, "a1b2")
	if err != nil {
		t.Fatal(err)
	}
	if token != "fresh-token" || c.Token() != token {
		t.Fatalf("token = %q, client token = %q", token, c.Token())
	}
	if captchaCalls != 1 || sessionCalls != 1 {
		t.Fatalf("calls = captcha %d, sessions %d", captchaCalls, sessionCalls)
	}
}
