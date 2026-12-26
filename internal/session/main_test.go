package session

import (
	"os"
	"testing"
)

// TestMain 把 HOME/USERPROFILE 指向临时目录，避免测试通过真实的 ~/.javdb-cli 读写
// device.json、route.json 等本机状态（测试用 mock 服务器签发的假设备凭据绝不能落盘到用户目录）。
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "javdb-session-test-home-*")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
