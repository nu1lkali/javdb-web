package collections

import (
	"os"
	"testing"
)

// TestMain 在 Windows 上同时隔离 USERPROFILE/HOMEDRIVE/HOMEPATH，避免只设置 HOME 的测试
// 把 mock 服务器返回的假设备凭据写进真实的 ~/.javdb-cli/device.json。
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "javdb-test-home-*")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	_ = os.Setenv("HOMEDRIVE", "")
	_ = os.Setenv("HOMEPATH", home)
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
