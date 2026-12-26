package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nu1lkali/javdb-web/internal/javdb/protocol/signature"
)

// TestNewRejectsNegativeRetries 验证负重试次数在构造期直接失败，不能进入请求循环。
func TestNewRejectsNegativeRetries(t *testing.T) {
	negative := -1
	if _, err := New(Options{Retries: &negative}); err == nil || !strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("New() error = %v, want non-negative retries error", err)
	}
}

func TestGetJSONMapsEnvelopeErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantAuth   bool
		wantAction string
	}{
		{
			name:       "auth action",
			status:     http.StatusOK,
			body:       `{"success":false,"action":"Unauthorized","message":"expired"}`,
			wantAuth:   true,
			wantAction: "Unauthorized",
		},
		{
			name:       "ordinary action",
			status:     http.StatusOK,
			body:       `{"success":false,"action":"BadRequest","message":"invalid"}`,
			wantAction: "BadRequest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			c, err := New(Options{Host: server.URL, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
			if err != nil {
				t.Fatal(err)
			}
			err = c.GetJSON("/api/test", nil, nil)
			if err == nil || !strings.Contains(err.Error(), tt.wantAction) {
				t.Fatalf("GetJSON error = %v, want action %q", err, tt.wantAction)
			}
			var authErr *AuthRequired
			if errors.As(err, &authErr) != tt.wantAuth {
				t.Fatalf("AuthRequired match = %t, want %t", errors.As(err, &authErr), tt.wantAuth)
			}
		})
	}
}

func TestGetJSONDecodesEnvelopeData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"value":"ok"}}`))
	}))
	defer server.Close()

	c, err := New(Options{Host: server.URL, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := c.GetJSON("/api/test", nil, &got); err != nil {
		t.Fatalf("GetJSON: %v", err)
	}
	if got["value"] != "ok" {
		t.Fatalf("decoded data = %#v", got)
	}
}

// TestGetJSONContextCancellation 验证 context 取消会让阻塞中的请求立刻返回，并且取消后
// 不再发起重试（默认重试计数下也不会空等退避）。
func TestGetJSONContextCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	defer server.Close()
	defer close(release) // 无论断言结果如何都让 handler 退出，避免测试内 goroutine 悬挂

	c, err := New(Options{Host: server.URL, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- c.GetJSONContext(ctx, "/api/v1/startup", nil, nil)
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GetJSONContext error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("GetJSONContext did not return after cancellation")
	}
}

// TestGetJSONContextCancelTearsDownServerRequest 验证取消后服务端请求 context 也被拆除，
// 证明没有悬挂的服务端请求 goroutine 持有连接。
func TestGetJSONContextCancelTearsDownServerRequest(t *testing.T) {
	started := make(chan struct{})
	serverObserved := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done() // 客户端断开连接后触发
		close(serverObserved)
	}))
	defer server.Close()

	c, err := New(Options{Host: server.URL, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- c.GetJSONContext(ctx, "/api/v1/startup", nil, nil)
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GetJSONContext error = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not return after cancellation")
	}
	select {
	case <-serverObserved:
	case <-time.After(5 * time.Second):
		t.Fatal("server never observed the client disconnect")
	}
}

// TestGetJSONContextZeroRetriesSingleRequest 验证显式零重试只发起一次真实请求（测速样本
// 不被重试污染），且错误原样返回。
func TestGetJSONContextZeroRetriesSingleRequest(t *testing.T) {
	zero := 0
	var count int32
	server := newClosingServer(&count)
	defer server.Close()

	c, err := New(Options{Host: server.URL, Retries: &zero, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.GetJSONContext(context.Background(), "/api/v1/startup", nil, nil)
	if err == nil {
		t.Fatal("expected network error from closed connection")
	}
	if got := atomic.LoadInt32(&count); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

// TestGetJSONDefaultRetriesUnchanged 验证 nil Retries 保持默认重试：网络错误下共 1+2 次尝试。
func TestGetJSONDefaultRetriesUnchanged(t *testing.T) {
	var count int32
	server := newClosingServer(&count)
	defer server.Close()

	c, err := New(Options{Host: server.URL, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.GetJSONContext(context.Background(), "/api/v1/startup", nil, nil)
	if err == nil {
		t.Fatal("expected network error from closed connection")
	}
	if got := atomic.LoadInt32(&count); got != 1+defaultRetries {
		t.Fatalf("requests = %d, want %d", got, 1+defaultRetries)
	}
}

// TestGetJSONContextPropagatesEnvelopeError 验证 context-aware 路径同样映射 App envelope 错误。
func TestGetJSONContextPropagatesEnvelopeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":false,"action":"BadRequest","message":"nope"}`))
	}))
	defer server.Close()

	c, err := New(Options{Host: server.URL, DeviceID: "fixture-device", DeviceSecret: "fixture-device-secret"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.GetJSONContext(context.Background(), "/api/v1/startup", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "BadRequest") {
		t.Fatalf("GetJSONContext error = %v, want action BadRequest", err)
	}
}

// newClosingServer 返回一个立即关闭底层连接（不发 HTTP 响应）的服务器，让客户端侧产生
// 可重试的网络错误，并记录每个请求的命中次数。
func newClosingServer(count *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(count, 1)
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		conn, _, _ := hj.Hijack()
		_ = conn.Close()
	}))
}

// TestXJDV2HeadersAndDeviceRegistration 验证首次请求自动登记设备，并在后续业务请求中
// 携带完整的 X-JD v2 签名头；同时验证登记请求使用公开 AppKey 而非设备凭据。
func TestXJDV2HeadersAndDeviceRegistration(t *testing.T) {
	var registerCalls, businessCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v2/devices" {
			atomic.AddInt32(&registerCalls, 1)
			for _, h := range []string{"x-jd-key", "x-jd-ts", "x-jd-nonce", "x-jd-sign"} {
				if r.Header.Get(h) == "" {
					t.Errorf("register missing header %q", h)
				}
			}
			if r.Header.Get("x-jd-key") != "zgderkluz0" {
				t.Errorf("register x-jd-key = %q", r.Header.Get("x-jd-key"))
			}
			if r.Header.Get("x-jd-device") != "" {
				t.Errorf("register must not send x-jd-device")
			}
			_, _ = w.Write([]byte(`{"success":1,"data":{"device_id":"dev-1","device_secret":"sec-1"}}`))
			return
		}
		atomic.AddInt32(&businessCalls, 1)
		for _, h := range []string{"x-jd-device", "x-jd-ts", "x-jd-nonce", "x-jd-sign"} {
			if r.Header.Get(h) == "" {
				t.Errorf("business missing header %q", h)
			}
		}
		if r.Header.Get("x-jd-device") != "dev-1" {
			t.Errorf("business x-jd-device = %q, want dev-1", r.Header.Get("x-jd-device"))
		}
		if r.Header.Get("x-jd-key") != "" {
			t.Errorf("business must not send x-jd-key")
		}
		if got := r.Header.Get("user-agent"); got != UserAgent {
			t.Errorf("user-agent = %q, want %q", got, UserAgent)
		}
		_, _ = w.Write([]byte(`{"success":1,"data":{"value":"ok"}}`))
	}))
	defer server.Close()

	c, err := New(Options{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		var got map[string]string
		if err := c.GetJSON("/api/test", nil, &got); err != nil {
			t.Fatal(err)
		}
	}
	if got := atomic.LoadInt32(&registerCalls); got != 1 {
		t.Fatalf("register calls = %d, want 1", got)
	}
	if got := atomic.LoadInt32(&businessCalls); got != 3 {
		t.Fatalf("business calls = %d, want 3", got)
	}
}

// TestXJDV2SignCoversQueryAndBody 验证签名随 query 与 body 变化，确认待签串覆盖两者。
func TestXJDV2SignCoversQueryAndBody(t *testing.T) {
	base := signature.Sign("dev", "secret", "GET", "/api/test", "a=1", nil, 100, "nonce")
	if same := signature.Sign("dev", "secret", "GET", "/api/test", "a=1", nil, 100, "nonce"); same != base {
		t.Fatal("sign not deterministic")
	}
	if other := signature.Sign("dev", "secret", "GET", "/api/test", "a=2", nil, 100, "nonce"); other == base {
		t.Fatal("sign did not cover query")
	}
	if other := signature.Sign("dev", "secret", "POST", "/api/test", "", []byte("a=1"), 100, "nonce"); other == base {
		t.Fatal("sign did not cover method/body")
	}
}

// TestDeviceExpiredSelfHealsWithZeroRetries 验证存储中残留失效设备时，即使零传输重试
// （自动选线 probe 场景）也会作废旧设备、重新登记并用新凭据重签重放，而不是直接失败。
func TestDeviceExpiredSelfHealsWithZeroRetries(t *testing.T) {
	var registerCalls, businessCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v2/devices" {
			atomic.AddInt32(&registerCalls, 1)
			_, _ = w.Write([]byte(`{"success":1,"data":{"device_id":"fresh-device","device_secret":"fresh-secret"}}`))
			return
		}
		atomic.AddInt32(&businessCalls, 1)
		if r.Header.Get("x-jd-device") != "fresh-device" {
			_, _ = w.Write([]byte(`{"success":0,"action":"DeviceExpired","message":"無效的簽名"}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":1,"data":{"value":"ok"}}`))
	}))
	defer server.Close()

	zero := 0
	c, err := New(Options{Host: server.URL, Retries: &zero, DeviceID: "stale-device", DeviceSecret: "stale-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := c.GetJSON("/api/v1/startup", nil, &got); err != nil {
		t.Fatalf("GetJSON after stale device = %v", err)
	}
	if got["value"] != "ok" {
		t.Fatalf("got = %+v, want ok", got)
	}
	if got := atomic.LoadInt32(&registerCalls); got != 1 {
		t.Fatalf("register calls = %d, want 1", got)
	}
	if got := atomic.LoadInt32(&businessCalls); got != 2 {
		t.Fatalf("business calls = %d, want 2", got)
	}
}
