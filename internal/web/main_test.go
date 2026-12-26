package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain isolates the Web package tests from the real ~/.javdb-cli profile:
// handlers touch auth.json, config.toml and the magnet index, and a test must
// never rewrite the user's saved accounts or crawl checkpoints.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "javdb-web-test-home-*")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	_ = os.Setenv("HOMEDRIVE", filepath.VolumeName(home))
	_ = os.Setenv("HOMEPATH", home[len(filepath.VolumeName(home)):])
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
