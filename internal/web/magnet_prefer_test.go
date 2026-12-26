package web

import "testing"

func TestExportNormalizePrefer(t *testing.T) {
	cases := map[string]string{
		"":         preferMax,
		"max":      preferMax,
		"cnsub":    preferCnsub,
		"CN":       preferCnsub,
		"sub":      preferCnsub,
		"chinese":  preferCnsub,
		"  LTX  ":  preferLtx,
		"ed2k":     preferEd2k,
		"ED2K":     preferEd2k,
		"all":      preferAll,
		"whatever": preferMax,
	}
	for in, want := range cases {
		if got := exportNormalizePrefer(in); got != want {
			t.Fatalf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestApplyMagnetPreference(t *testing.T) {
	s := &Server{}
	cases := []struct {
		name     string
		prefer   string
		row      magnetExportRow
		wantKept string
		wantLink string
		wantFall bool
	}{
		{
			name:     "main magnet",
			prefer:   preferMax,
			row:      magnetExportRow{MaxLink: "magnet:max"},
			wantKept: "主磁力", wantLink: "magnet:max",
		},
		{
			name:     "chinese edition present",
			prefer:   preferCnsub,
			row:      magnetExportRow{MaxLink: "magnet:max", SubLink: "magnet:sub"},
			wantKept: "中字", wantLink: "magnet:sub",
		},
		{
			// The requested edition is missing: keep the main magnet and say so
			// instead of leaving the row blank.
			name:     "chinese edition missing falls back",
			prefer:   preferCnsub,
			row:      magnetExportRow{MaxLink: "magnet:max"},
			wantKept: "主磁力(无中字)", wantLink: "magnet:max", wantFall: true,
		},
		{
			name:     "ltx edition present",
			prefer:   preferLtx,
			row:      magnetExportRow{MaxLink: "magnet:max", LtxLink: "magnet:ltx"},
			wantKept: "LTX", wantLink: "magnet:ltx",
		},
		{
			name:     "ltx edition missing falls back",
			prefer:   preferLtx,
			row:      magnetExportRow{MaxLink: "magnet:max"},
			wantKept: "主磁力(无LTX)", wantLink: "magnet:max", wantFall: true,
		},
		{
			name:     "ed2k present",
			prefer:   preferEd2k,
			row:      magnetExportRow{MaxLink: "magnet:max", Ed2kLink: "ed2k://a", Ed2kCount: 1},
			wantKept: "ED2K", wantLink: "ed2k://a",
		},
		{
			name:     "ed2k missing falls back to main magnet",
			prefer:   preferEd2k,
			row:      magnetExportRow{MaxLink: "magnet:max"},
			wantKept: "主磁力(无ED2K)", wantLink: "magnet:max", wantFall: true,
		},
		{
			name:     "all editions keeps no single link",
			prefer:   preferAll,
			row:      magnetExportRow{MaxLink: "magnet:max", SubLink: "magnet:sub", LtxLink: "magnet:ltx"},
			wantKept: "全部",
		},
		{
			name:     "no magnets at all",
			prefer:   preferMax,
			wantKept: "无磁力", wantFall: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := tc.row
			s.applyMagnetPreference(&row, tc.prefer)
			if row.Kept != tc.wantKept {
				t.Fatalf("Kept = %q, want %q", row.Kept, tc.wantKept)
			}
			if row.KeptLink != tc.wantLink {
				t.Fatalf("KeptLink = %q, want %q", row.KeptLink, tc.wantLink)
			}
			if row.fallback != tc.wantFall {
				t.Fatalf("fallback = %v, want %v", row.fallback, tc.wantFall)
			}
		})
	}
}
