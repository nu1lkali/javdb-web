// Package testdevice 为离线 HTTP 测试夹具提供设备登记响应。
package testdevice

import (
	"fmt"
	"net/http"
	"net/http/httptest"
)

const devicePath = "/api/v2/devices"

// NewServer 返回注册了设备登记端点的测试服务器，其余请求交给 handler。
func NewServer(handler http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(Wrap(handler))
}

// Wrap 在 handler 前处理 POST /api/v2/devices，返回固定的合成设备凭据。
func Wrap(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == devicePath {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"success":1,"data":{"device_id":"fixture-device","device_secret":"fixture-device-secret"}}`)
			return
		}
		handler(w, r)
	}
}
