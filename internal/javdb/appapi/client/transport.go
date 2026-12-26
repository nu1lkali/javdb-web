// Package client 持有签名 App API 的 HTTP transport 与公共请求处理。
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	http "github.com/bogdanfinn/fhttp"

	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/device"
	"github.com/nu1lkali/javdb-web/internal/javdb/appapi/model"
	"github.com/nu1lkali/javdb-web/internal/javdb/protocol/httpx"
	"github.com/nu1lkali/javdb-web/internal/javdb/protocol/signature"
	sdkdevice "github.com/nu1lkali/javdb-web/sdk/device"
)

const (
	AppVersion       = model.AppVersion
	AppVersionNumber = model.AppVersionNumber
	UserAgent        = model.UserAgent
	HostMirror       = model.HostMirror
	HostMain         = model.HostMain

	// defaultRetries 是普通业务请求的默认重试次数。
	defaultRetries = 2
)

// Auth actions that mean the bearer token is missing/invalid.
var authActions = map[string]bool{
	"JWTVerificationError": true,
	"Unauthorized":         true,
	"LoginRequired":        true,
	"TokenInvalid":         true,
	"TokenExpired":         true,
}

// Error 和 AuthRequired 通过 alias 保持与 model 及公开 SDK 的类型身份一致。
type Error = model.Error
type AuthRequired = model.AuthRequired

// Client talks to /api/v1..v4 with X-JD v2 request signatures.
type Client struct {
	http       *httpx.Client
	host       string
	token      string
	tokenMu    sync.RWMutex
	deviceUUID string
	devices    *device.Manager
	lang       string
	public     map[string]string
	retries    int
}

// Options 是 model.Options 的兼容 alias。
type Options = model.Options

// New constructs a signed API client.
func New(opts Options) (*Client, error) {
	// nil 表示默认重试 2 次；显式 0 表示零重试（测速/探测场景）。负值会让请求循环
	// 跳过所有尝试，必须在分配 HTTP transport 前拒绝。
	retries := defaultRetries
	if opts.Retries != nil {
		if *opts.Retries < 0 {
			return nil, fmt.Errorf("retries must be non-negative")
		}
		retries = *opts.Retries
	}
	if opts.Host == "" {
		opts.Host = HostMirror
	}
	opts.Host = strings.TrimRight(opts.Host, "/")
	if opts.Lang == "" {
		opts.Lang = "en"
	}
	if opts.AppChannel == "" {
		opts.AppChannel = "official"
	}
	if opts.SystemVersion == "" {
		opts.SystemVersion = "13"
	}
	if opts.DeviceModel == "" {
		opts.DeviceModel = "Pixel 6"
	}
	if opts.DeviceName == "" {
		opts.DeviceName = "Pixel"
	}
	if opts.DeviceUUID == "" {
		opts.DeviceUUID = newDeviceUUID()
	}
	hc, err := httpx.New(httpx.Options{Proxy: opts.Proxy, Timeout: opts.Timeout})
	if err != nil {
		return nil, err
	}
	devices := opts.DeviceManager
	if devices == nil {
		devices = device.NewManager(opts.DeviceStore, sdkdevice.Credentials{
			DeviceID:     opts.DeviceID,
			DeviceSecret: opts.DeviceSecret,
		})
	}
	return &Client{
		http:       hc,
		host:       opts.Host,
		token:      opts.Token,
		deviceUUID: opts.DeviceUUID,
		devices:    devices,
		lang:       opts.Lang,
		retries:    retries,
		public: map[string]string{
			"app_channel":        opts.AppChannel,
			"app_version":        AppVersion,
			"app_version_number": AppVersionNumber,
			"platform":           "android",
			"system_version":     opts.SystemVersion,
			"device_model":       opts.DeviceModel,
			"device_name":        opts.DeviceName,
			"device_uuid":        opts.DeviceUUID,
		},
	}, nil
}

// SetToken updates the bearer token.
func (c *Client) SetToken(token string) { c.tokenMu.Lock(); defer c.tokenMu.Unlock(); c.token = token }

// Token returns the current bearer token.
func (c *Client) Token() string { c.tokenMu.RLock(); defer c.tokenMu.RUnlock(); return c.token }

// DeviceUUID returns the device id used in public params.
func (c *Client) DeviceUUID() string { return c.deviceUUID }

// Language returns the language used by request headers.
func (c *Client) Language() string { return c.lang }

// SetLanguage temporarily changes the language used by request headers.
func (c *Client) SetLanguage(lang string) { c.lang = lang }

// DeviceManager returns the manager sharing registered device credentials.
func (c *Client) DeviceManager() *device.Manager { return c.devices }

// CloseIdleConnections 释放短生命周期 client 的空闲连接。
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }

// FetchMedia 获取未经过 App envelope 包装的媒体资源,供 media 包通过 callback 使用。
// ctx 贯穿媒体请求，取消时立即中断网络读取。成功时由调用方负责关闭返回的 body；
// transport 不把媒体响应一次性读入内存,由上层按用途流式消费。
func (c *Client) FetchMedia(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid media URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("unsupported media URL scheme %q", u.Scheme)
	}
	resp, err := c.http.GetWithContext(ctx, rawURL, map[string]string{"user-agent": UserAgent})
	if err != nil {
		return nil, fmt.Errorf("request media: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		statusErr := fmt.Errorf("media request returned HTTP %d", resp.StatusCode)
		if closeErr := resp.Body.Close(); closeErr != nil {
			return nil, errors.Join(statusErr, fmt.Errorf("close media response after HTTP %d: %w", resp.StatusCode, closeErr))
		}
		return nil, statusErr
	}
	return resp.Body, nil
}

// headers 构造一次 X-JD v2 请求头。deviceID 非空表示已登记设备，使用 x-jd-device
// 与 device_secret 签名；为空表示登记新设备，使用 x-jd-key 与 AppKey 签名。
// body 必须与实际发送的字节一致。
func (c *Client) headers(ctx context.Context, deviceID, secret, method, path, query string, body []byte) (http.Header, error) {
	ts := time.Now().Unix()
	nonce, err := signature.Nonce()
	if err != nil {
		return nil, fmt.Errorf("generate request nonce: %w", err)
	}
	id := deviceID
	if id == "" {
		id = signature.AppKeyID
	}
	h := http.Header{}
	h.Set(signature.HeaderTimestamp, fmt.Sprintf("%d", ts))
	h.Set(signature.HeaderNonce, nonce)
	h.Set(signature.HeaderSign, signature.Sign(id, secret, method, path, query, body, ts, nonce))
	if deviceID == "" {
		h.Set(signature.HeaderKey, signature.AppKeyID)
	} else {
		h.Set(signature.HeaderDevice, deviceID)
	}
	h.Set("accept-language", c.Language())
	h.Set("connection", "keep-alive")
	h.Set("user-agent", UserAgent)
	if deviceID != "" {
		if token := c.Token(); token != "" {
			h.Set("authorization", "Bearer "+token)
		}
	}
	return h, nil
}

// registerDevice 向当前 host 登记一台设备并返回服务端签发的凭据。
func (c *Client) registerDevice(ctx context.Context) (sdkdevice.Credentials, error) {
	const path = "/api/v2/devices"
	hdrs, err := c.headers(ctx, "", signature.AppKey, http.MethodPost, path, "", nil)
	if err != nil {
		return sdkdevice.Credentials{}, err
	}
	resp, err := c.http.PostFormWithContext(ctx, c.host+path, nil, headerMap(hdrs))
	if err != nil {
		return sdkdevice.Credentials{}, err
	}
	raw, err := c.parseResponse(resp)
	if err != nil {
		return sdkdevice.Credentials{}, err
	}
	var data sdkdevice.Credentials
	if err := json.Unmarshal(raw, &data); err != nil {
		return sdkdevice.Credentials{}, fmt.Errorf("decode device registration: %w", err)
	}
	if data.DeviceID == "" || data.DeviceSecret == "" {
		return sdkdevice.Credentials{}, fmt.Errorf("device registration returned incomplete credentials")
	}
	return data, nil
}

// deviceCredentials 返回当前设备凭据，进程内并发请求共享同一组登记结果。
func (c *Client) deviceCredentials(ctx context.Context) (sdkdevice.Credentials, error) {
	creds, err := c.devices.Credentials(ctx, c.registerDevice)
	if err != nil {
		return sdkdevice.Credentials{}, fmt.Errorf("device credentials: %w", err)
	}
	return creds, nil
}

func headerMap(h http.Header) map[string]string {
	hm := make(map[string]string, len(h))
	for k, vs := range h {
		if len(vs) > 0 {
			hm[k] = vs[0]
		}
	}
	return hm
}

func (c *Client) mergeParams(extra map[string]string) url.Values {
	q := url.Values{}
	for k, v := range c.public {
		q.Set(k, v)
	}
	for k, v := range extra {
		if v == "" {
			continue
		}
		q.Set(k, v)
	}
	return q
}

type envelope struct {
	Success any             `json:"success"`
	Action  string          `json:"action"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func successTruthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t == "1" || strings.EqualFold(t, "true")
	case json.Number:
		n, _ := t.Int64()
		return n != 0
	default:
		return v != nil
	}
}

// doContext 发送一次签名请求（GET/DELETE 参数进 query，POST 参数进 body）。
func (c *Client) doContext(ctx context.Context, method, path string, extra map[string]string, retries int) (json.RawMessage, error) {
	return c.request(ctx, method, path, extra, retries, false)
}

// doFormContext 发送参数进 body 的签名请求（如 DELETE with body）。
func (c *Client) doFormContext(ctx context.Context, method, path string, form map[string]string, retries int) (json.RawMessage, error) {
	return c.request(ctx, method, path, form, retries, true)
}

// request 执行签名请求及传输重试，并处理 DeviceExpired 重新登记。
// 已登记设备被服务端判定 DeviceExpired 时重新登记一次并用新凭据重签请求，不占用传输重试次数。
func (c *Client) request(ctx context.Context, method, path string, extra map[string]string, retries int, useBody bool) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	deviceRetried := false
	for attempt := 0; ; attempt++ {
		raw, creds, err := c.attempt(ctx, method, path, extra, useBody)
		if err == nil {
			return raw, nil
		}
		var apiErr *Error
		if !deviceRetried && errors.As(err, &apiErr) && apiErr.Action == "DeviceExpired" {
			// 存储中的设备可能来自旧版本、已失效或登记不完整；无论本次是否允许传输重试，
			// 都作废旧设备、重新登记一次并用新凭据重签重放（握手在验签阶段即被拒绝，
			// 业务请求体尚未被服务端消费，重放是安全的）。
			c.devices.Invalidate(creds)
			deviceRetried = true
			attempt--
			continue
		}
		var transportErr *requestTransportError
		if attempt >= retries || !errors.As(err, &transportErr) || ctx.Err() != nil {
			return raw, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
		}
	}
}

// attempt 发起一次带设备签名和当前公共参数的请求，返回解码结果与本次使用的凭据。
func (c *Client) attempt(ctx context.Context, method, path string, extra map[string]string, useBody bool) (json.RawMessage, sdkdevice.Credentials, error) {
	params := c.mergeParams(extra)
	u := c.host + path
	query := ""
	var body []byte
	if method == http.MethodPost || useBody {
		body = []byte(params.Encode())
	} else {
		query = params.Encode()
	}
	creds, err := c.deviceCredentials(ctx)
	if err != nil {
		return nil, creds, err
	}
	hdrs, err := c.headers(ctx, creds.DeviceID, creds.DeviceSecret, method, path, query, body)
	if err != nil {
		return nil, creds, err
	}
	hm := headerMap(hdrs)
	var resp *http.Response
	switch method {
	case http.MethodGet, http.MethodDelete:
		full := u
		if query != "" {
			full = u + "?" + query
		}
		if method == http.MethodGet {
			resp, err = c.http.GetWithContext(ctx, full, hm)
		} else {
			resp, err = c.http.DeleteWithContext(ctx, full, hm)
		}
	case http.MethodPatch:
		// PATCH carries its payload in the query string, matching the upstream rename endpoint.
		full := u
		if query != "" {
			full = u + "?" + query
		}
		resp, err = c.http.DoFormWithContext(ctx, http.MethodPatch, full, nil, hm)
	default: // POST form / DELETE with body; body 与签名输入使用同一份编码结果
		hm["content-type"] = "application/x-www-form-urlencoded"
		req, reqErr := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
		if reqErr != nil {
			return nil, creds, reqErr
		}
		for k, v := range hm {
			req.Header.Set(k, v)
		}
		resp, err = c.http.Do(req)
	}
	if err != nil {
		return nil, creds, &requestTransportError{err: err}
	}
	raw, err := c.parseResponse(resp)
	return raw, creds, err
}

// requestTransportError 标记 HTTP 发送阶段失败，供 request 区分可重试的传输错误与响应解码错误。
type requestTransportError struct{ err error }

func (e *requestTransportError) Error() string { return e.err.Error() }
func (e *requestTransportError) Unwrap() error { return e.err }

// parseResponse unwraps the signed-API envelope shared by every request.
func (c *Client) parseResponse(resp *http.Response) (json.RawMessage, error) {
	body, err := httpx.ReadAll(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("decode: %w; body=%s", err, truncate(string(body), 200))
	}
	if !successTruthy(env.Success) {
		ae := Error{Action: env.Action, Message: env.Message}
		if authActions[env.Action] {
			return nil, &AuthRequired{API: ae}
		}
		return nil, &ae
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return json.RawMessage("{}"), nil
	}
	return env.Data, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// GetJSON performs a signed GET and unmarshals data into dest (optional).
func (c *Client) GetJSON(path string, params map[string]string, dest any) error {
	return c.GetJSONContext(context.Background(), path, params, dest)
}

// GetJSONContext performs a signed GET with an explicit context.
func (c *Client) GetJSONContext(ctx context.Context, path string, params map[string]string, dest any) error {
	raw, err := c.doContext(ctx, http.MethodGet, path, params, c.retries)
	if err != nil {
		return err
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

// PostFormJSON performs a signed POST form and unmarshals data.
func (c *Client) PostFormJSON(path string, form map[string]string, dest any) error {
	return c.PostFormJSONContext(context.Background(), path, form, dest)
}

// PostFormJSONContext performs a signed POST form with an explicit context.
func (c *Client) PostFormJSONContext(ctx context.Context, path string, form map[string]string, dest any) error {
	raw, err := c.doContext(ctx, http.MethodPost, path, form, c.retries)
	if err != nil {
		return err
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

// PostFormJSONOnceContext 提交单次签名 POST 表单，不在传输错误后自动重试。
// 验证码是一次性凭据，重放会消费失败，因此登录提交必须走这里。
func (c *Client) PostFormJSONOnceContext(ctx context.Context, path string, form map[string]string, dest any) error {
	raw, err := c.doContext(ctx, http.MethodPost, path, form, 0)
	if err != nil {
		return err
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

// DeleteJSON performs a signed DELETE.
func (c *Client) DeleteJSON(path string, params map[string]string, dest any) error {
	return c.DeleteJSONContext(context.Background(), path, params, dest)
}

// DeleteFormJSON performs a signed DELETE whose payload travels in the body.
// Batch removal endpoints read their ids from there, not from the query.
func (c *Client) DeleteFormJSON(path string, form map[string]string, dest any) error {
	return c.DeleteFormJSONContext(context.Background(), path, form, dest)
}

// DeleteFormJSONContext performs a signed DELETE body with an explicit context.
func (c *Client) DeleteFormJSONContext(ctx context.Context, path string, form map[string]string, dest any) error {
	raw, err := c.doFormContext(ctx, http.MethodDelete, path, form, c.retries)
	if err != nil {
		return err
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

// PatchJSON performs a signed PATCH whose payload travels in the query string.
func (c *Client) PatchJSON(path string, params map[string]string, dest any) error {
	return c.PatchJSONContext(context.Background(), path, params, dest)
}

// PatchJSONContext performs a signed PATCH with an explicit context.
func (c *Client) PatchJSONContext(ctx context.Context, path string, params map[string]string, dest any) error {
	raw, err := c.doContext(ctx, http.MethodPatch, path, params, c.retries)
	if err != nil {
		return err
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(raw, dest)
}

// DeleteJSONContext performs a signed DELETE with an explicit context.
func (c *Client) DeleteJSONContext(ctx context.Context, path string, params map[string]string, dest any) error {
	raw, err := c.doContext(ctx, http.MethodDelete, path, params, c.retries)
	if err != nil {
		return err
	}
	if dest == nil {
		return nil
	}
	return json.Unmarshal(raw, dest)
}
