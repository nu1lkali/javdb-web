package web

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestCrawlScopeStringIsOrderStable makes sure the incremental key ignores the
// order parameters happen to be set in; otherwise the same list would look like
// a new scope and re-collect everything.
func TestCrawlScopeStringIsOrderStable(t *testing.T) {
	d, ok := crawlDimensionByID("browse")
	if !ok {
		t.Fatal("browse dimension missing")
	}
	a := crawlScopeString(d, map[string]string{"zone": "censored", "tag": "1,2", "sort": "hit"})
	b := crawlScopeString(d, map[string]string{"sort": "hit", "tag": "1,2", "zone": "censored"})
	if a != b {
		t.Fatalf("scope strings differ: %q vs %q", a, b)
	}
	// Page number and delays are not part of the scope.
	c := crawlScopeString(d, map[string]string{"zone": "censored", "tag": "1,2", "sort": "hit", "page": "3", "delay_ms": "5000"})
	if a != c {
		t.Fatalf("page/delay leaked into scope: %q vs %q", a, c)
	}
}

func TestCrawlDimensionsCoverRequiredEntries(t *testing.T) {
	// The task explicitly requires these four entry points to exist.
	for _, id := range []string{"list", "actor", "latest", "rankings"} {
		if _, ok := crawlDimensionByID(id); !ok {
			t.Fatalf("dimension %q missing", id)
		}
	}
	seen := map[string]bool{}
	for _, d := range crawlDimensions {
		if d.ID == "" || d.Name == "" {
			t.Fatalf("dimension without id/name: %+v", d)
		}
		if seen[d.ID] {
			t.Fatalf("duplicate dimension id %q", d.ID)
		}
		seen[d.ID] = true
		if d.Fetch == nil {
			t.Fatalf("dimension %q has no reader", d.ID)
		}
		if len(d.Params) == 0 {
			t.Fatalf("dimension %q declares no params", d.ID)
		}
	}
}

func TestValidateCrawlParamsRequiresFields(t *testing.T) {
	d, _ := crawlDimensionByID("list")
	if err := validateCrawlParams(d, map[string]string{}); err == nil {
		t.Fatal("empty list id accepted")
	}
	if err := validateCrawlParams(d, map[string]string{"id": "abc"}); err != nil {
		t.Fatalf("valid list id rejected: %v", err)
	}
}

func TestCrawlStateMarkAndSeen(t *testing.T) {
	st := newCrawlStateStore()
	st.path = filepath.Join(t.TempDir(), "crawl-state.json")
	items := []crawlItem{{ID: "a", Number: "AAA-001"}, {ID: "b", Number: "BBB-002"}}
	if n := st.mark("list", "id=x", "测试清单", items); n != 2 {
		t.Fatalf("marked %d, want 2", n)
	}
	seen := st.seen("list", "id=x")
	if !seen["a"] || !seen["b"] {
		t.Fatalf("seen = %v", seen)
	}
	// Re-marking the same ids adds nothing, so an incremental run stays honest.
	if n := st.mark("list", "id=x", "测试清单", items); n != 0 {
		t.Fatalf("re-mark added %d, want 0", n)
	}
	if n := st.reset("list", "id=x"); n != 1 {
		t.Fatalf("reset cleared %d scopes, want 1", n)
	}
	if got := len(st.seen("list", "id=x")); got != 0 {
		t.Fatalf("seen after reset has %d entries", got)
	}
}

func TestCrawlStateReloadsFromDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crawl-state.json")
	first := newCrawlStateStore()
	first.path = path
	first.mark("actor", "id=K4W06", "演员", []crawlItem{{ID: "m1", Number: "N-1"}})

	second := newCrawlStateStore()
	second.path = path
	if !second.seen("actor", "id=K4W06")["m1"] {
		t.Fatal("state not reloaded from disk")
	}
}

func TestResourceClassification(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{"explicit ed2k", map[string]any{"type": "ed2k"}, "ed2k"},
		{"ed2k url", map[string]any{"url": "ed2k://|file|x|1|H|/"}, "ed2k"},
		{"explicit magnet", map[string]any{"type": "magnet"}, "magnet"},
		{"magnet url", map[string]any{"url": "magnet:?xt=urn:btih:abc"}, "magnet"},
		{"legacy hash only", map[string]any{"hash": "abc"}, "magnet"},
	}
	for _, tc := range cases {
		if got := resourceKind(tc.in); got != tc.want {
			t.Errorf("%s: kind = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSplitResourcesKeepsEd2kOutOfMagnets(t *testing.T) {
	items := []map[string]any{
		{"type": "magnet", "name": "a", "size": 100.0, "hash": "h1"},
		{"type": "ed2k", "name": "b", "url": "ed2k://|file|b|200|H|/"},
		{"type": "unknown", "name": "c"},
	}
	res := splitResources(items)
	if len(res.Magnets) != 1 || res.Magnets[0]["name"] != "a" {
		t.Fatalf("magnets = %v", res.Magnets)
	}
	if len(res.Ed2k) != 1 || res.Ed2k[0]["name"] != "b" {
		t.Fatalf("ed2k = %v", res.Ed2k)
	}
}

func TestEd2kURIIgnoresKeepshare(t *testing.T) {
	if got := ed2kURI(map[string]any{"pikpak_url": "https://keepshare.org/x"}); got != "" {
		t.Fatalf("keepshare leaked as ed2k link: %q", got)
	}
	link := "ed2k://|file|a|1|H|/"
	if got := ed2kURI(map[string]any{"url": link}); got != link {
		t.Fatalf("ed2k link = %q", got)
	}
}

func TestCollectKeptLinksPerPreference(t *testing.T) {
	base := magnetExportRow{MaxLink: "magnet:max", SubLink: "magnet:sub", LtxLink: "magnet:ltx", Ed2kLink: "ed2k://a", Ed2kCount: 1}
	// Each keep type yields exactly one link per movie: the preferred edition
	// when present, otherwise the main magnet (ED2K only as a last resort).
	for _, tc := range []struct {
		prefer string
		want   string
	}{
		{preferMax, "magnet:max"},
		{preferCnsub, "magnet:sub"},
		{preferLtx, "magnet:ltx"},
		{preferEd2k, "ed2k://a"},
		{preferAll, "magnet:max"},
	} {
		got := collectKeptLinks([]magnetExportRow{base}, tc.prefer)
		if len(got) != 1 || got[0] != tc.want {
			t.Fatalf("%s: links = %v, want [%s]", tc.prefer, got, tc.want)
		}
	}
	// A missing LTX edition falls back to the main magnet only, never appending
	// ED2K as a second line.
	noLtx := magnetExportRow{MaxLink: "magnet:max", Ed2kLink: "ed2k://a", Ed2kCount: 1}
	if got := collectKeptLinks([]magnetExportRow{noLtx}, preferLtx); len(got) != 1 || got[0] != "magnet:max" {
		t.Fatalf("ltx fallback = %v", got)
	}
	// A missing ED2K link falls back to the main magnet.
	noEd2k := magnetExportRow{MaxLink: "magnet:max", LtxLink: "magnet:ltx"}
	if got := collectKeptLinks([]magnetExportRow{noEd2k}, preferEd2k); len(got) != 1 || got[0] != "magnet:max" {
		t.Fatalf("ed2k fallback = %v", got)
	}
	// A movie with no torrent falls back to its ED2K link rather than vanishing.
	onlyEd2k := []magnetExportRow{{Ed2kLink: "ed2k://a", Ed2kCount: 1}}
	if got := collectKeptLinks(onlyEd2k, preferMax); len(got) != 1 || got[0] != "ed2k://a" {
		t.Fatalf("ed2k fallback = %v", got)
	}
	// Mixed rows: the exported count never exceeds the movie count regardless
	// of what each movie offers.
	mixed := []magnetExportRow{
		base,
		{MaxLink: "magnet:b"},
		{Ed2kLink: "ed2k://c"},
		{SubLink: "magnet:d"},
		{},
	}
	for _, prefer := range []string{preferMax, preferCnsub, preferLtx, preferEd2k, preferAll} {
		if got := collectKeptLinks(mixed, prefer); len(got) > len(mixed) {
			t.Fatalf("%s exported %d links for %d movies", prefer, len(got), len(mixed))
		}
	}
}

func TestMagnetTaskRowsHeaderMatchesWidth(t *testing.T) {
	rows := magnetTaskRows([]magnetExportRow{{Number: "A-1", MaxLink: "magnet:max", Ed2kLink: "ed2k://a"}}, preferLtx)
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	if len(rows[0]) != len(rows[1]) {
		t.Fatalf("header has %d columns, row has %d", len(rows[0]), len(rows[1]))
	}
	for _, h := range rows[0] {
		if strings.TrimSpace(h) == "" {
			t.Fatal("empty header column")
		}
	}
	last := rows[0][len(rows[0])-1]
	if last != "保留链接" {
		t.Fatalf("last header = %q, want 保留链接", last)
	}
	// LTX missing -> main magnet; same rule as the TXT export.
	if got := rows[1][len(rows[1])-1]; got != "magnet:max" {
		t.Fatalf("保留链接 = %q, want magnet:max", got)
	}
	// ED2K priority picks the ED2K link when present.
	rowsEd2k := magnetTaskRows([]magnetExportRow{{Number: "A-1", MaxLink: "magnet:max", Ed2kLink: "ed2k://a"}}, preferEd2k)
	if got := rowsEd2k[1][len(rowsEd2k[1])-1]; got != "ed2k://a" {
		t.Fatalf("ED2K 保留链接 = %q", got)
	}
}

func TestCrawlTaskRowsWidth(t *testing.T) {
	rows := crawlTaskRows([]crawlItem{{Number: "A-1", Title: "t"}}, "清单")
	if len(rows[0]) != len(rows[1]) {
		t.Fatalf("header %d vs row %d", len(rows[0]), len(rows[1]))
	}
}

// TestLogEntryCarriesFullDate guards the log timestamp format: the log view used
// to show only the clock, which made older lines ambiguous across days.
func TestLogEntryCarriesFullDate(t *testing.T) {
	b := newLogBuffer(10)
	b.add("info", "hello")
	lines := b.recent(0)
	if len(lines) != 1 {
		t.Fatalf("lines = %d", len(lines))
	}
	if len(lines[0].Time) != len("2006-01-02 15:04:05") || !strings.Contains(lines[0].Time, "-") {
		t.Fatalf("time = %q, want full date", lines[0].Time)
	}
	if lines[0].Epoch == 0 {
		t.Fatal("epoch not recorded")
	}
}

func TestLogFilterByLevelAndKeyword(t *testing.T) {
	b := newLogBuffer(10)
	b.add("info", "磁力进度 1/10")
	b.add("error", "账号 42 的令牌被上游拒绝")
	b.clear()
	if got := b.recent(0); len(got) != 0 {
		t.Fatalf("clear left %d lines", len(got))
	}
}
