package web

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func appendFile(path, text string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(text)
	return err
}

func isolateIndexHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("HOMEDRIVE", filepath.VolumeName(dir))
	t.Setenv("HOMEPATH", dir[len(filepath.VolumeName(dir)):])
	return dir
}

// A list's finished magnet rows survive in a per-list index; a rerun reuses
// them without any upstream request or pacing wait, and another scope stays
// untouched. This is what makes a stop at 200/500 resume at item 201.
func TestMagnetIndexResumesWithoutFetching(t *testing.T) {
	isolateIndexHome(t)
	store := newMagnetIndexStore()
	scope := magnetIndexScope{Dimension: "list", Scope: "abc-123", Label: "测试清单"}
	first := magnetExportRow{Number: "ABC-001", Title: "一", Source: "清单", Status: "ok", MagnetCount: 2, MaxTitle: "m1", MaxLink: "magnet:?xt=urn:btih:1", SubCount: 1}
	second := magnetExportRow{Number: "ABC-002", Title: "二", Source: "清单", Status: "ok: 无资源"}
	if err := store.record(scope.Dimension, scope.Scope, scope.Label, "id1", first); err != nil {
		t.Fatal(err)
	}
	if err := store.record(scope.Dimension, scope.Scope, scope.Label, "id2", second); err != nil {
		t.Fatal(err)
	}
	// A different list never sees these rows.
	if got := store.load("list", "other"); len(got) != 0 {
		t.Fatalf("other scope leaked %d rows", len(got))
	}

	// Fresh store instance simulates a restart / switched account: data comes from disk.
	reloaded := newMagnetIndexStore()
	items := []crawlItem{
		{ID: "id1", Number: "ABC-001", Title: "一"},
		{ID: "id2", Number: "ABC-002", Title: "二"},
	}
	server := &Server{magnetIndex: reloaded}
	start := time.Now()
	rows, stats := server.runMagnetsExport(context.Background(), items, preferAll, "清单", 4*time.Second, 8*time.Second, &scope, nil)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("cached rows waited for pacing: %s", elapsed)
	}
	if len(rows) != 2 || stats.Resumed != 2 || stats.Success != 2 {
		t.Fatalf("rows=%d stats=%+v", len(rows), stats)
	}
	if rows[0].MaxLink != first.MaxLink || rows[0].Kept != "全部" || rows[1].Status != "ok: 无资源" {
		t.Fatalf("reused rows lost fields: %+v", rows)
	}
	snapshot := reloaded.snapshot()
	if len(snapshot) != 1 || snapshot[0].Items != 2 || snapshot[0].Label != scope.Label {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if removed := reloaded.clear(scope.Dimension, scope.Scope); removed != 1 {
		t.Fatalf("cleared %d scopes, want 1", removed)
	}
	if got := reloaded.load(scope.Dimension, scope.Scope); len(got) != 0 {
		t.Fatalf("rows remain after clear: %d", len(got))
	}
}

// An index line left half-written by a crash is ignored while earlier rows stay
// usable.
func TestMagnetIndexIgnoresTornTailLine(t *testing.T) {
	isolateIndexHome(t)
	store := newMagnetIndexStore()
	scope := magnetIndexScope{Dimension: "actor", Scope: "x", Label: "演员"}
	if err := store.record(scope.Dimension, scope.Scope, scope.Label, "id1", magnetExportRow{Number: "A-1", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	indexPath, _ := store.files(scope.Dimension, scope.Scope)
	if err := appendFile(indexPath, "{\"id\":\"id2\",\"row\":{\"num"); err != nil {
		t.Fatal(err)
	}
	got := store.load(scope.Dimension, scope.Scope)
	if len(got) != 1 || got["id1"].Number != "A-1" {
		t.Fatalf("loaded %+v", got)
	}
}
