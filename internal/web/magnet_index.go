package web

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nu1lkali/javdb-web/internal/config/paths"
)

// magnetIndexDirName is the directory under the app config dir that holds one
// append-only index per crawl scope (a list, actor, rankings page, ...).
const magnetIndexDirName = "magnet-index"

// magnetIndexEntry is one line of a scope index. Rows are keyed by movie id so
// a rerun (even under a different account) can skip movies already fetched.
type magnetIndexEntry struct {
	ID        string          `json:"id"`
	Row       magnetExportRow `json:"row"`
	UpdatedAt string          `json:"updated_at"`
}

// magnetIndexMeta is the human-readable header of one scope index file.
type magnetIndexMeta struct {
	Dimension string `json:"dimension"`
	Scope     string `json:"scope"`
	Label     string `json:"label"`
	Count     int    `json:"count"`
	UpdatedAt string `json:"updated_at"`
	CreatedAt string `json:"created_at"`
}

// magnetIndexView is the client-facing summary shown in the Web UI.
type magnetIndexView struct {
	Dimension string `json:"dimension"`
	Scope     string `json:"scope"`
	Label     string `json:"label"`
	Items     int    `json:"items"`
	UpdatedAt string `json:"updated_at"`
	CreatedAt string `json:"created_at"`
}

// magnetIndexStore persists successful magnet rows per scope as NDJSON. Each
// successful movie is appended immediately, so a run stopped by risk control,
// a crash or a user cancel keeps everything fetched so far; the next run merges
// those rows with the remaining movies instead of starting over.
type magnetIndexStore struct {
	mu   sync.Mutex
	dir  string
	meta map[string]magnetIndexMeta
}

func newMagnetIndexStore() *magnetIndexStore {
	return &magnetIndexStore{meta: map[string]magnetIndexMeta{}}
}

func (st *magnetIndexStore) baseDir() string {
	if st.dir != "" {
		return st.dir
	}
	dir, err := paths.Dir()
	if err != nil {
		return ""
	}
	st.dir = filepath.Join(dir, magnetIndexDirName)
	return st.dir
}

// magnetScopeHash turns an arbitrary scope identity into a safe file name.
func magnetScopeHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:12])
}

func magnetScopeKey(dimension, scope string) string {
	if scope == "" {
		return dimension
	}
	return dimension + "|" + scope
}

func (st *magnetIndexStore) files(dimension, scope string) (indexPath, metaPath string) {
	base := st.baseDir()
	if base == "" {
		return "", ""
	}
	hash := magnetScopeHash(magnetScopeKey(dimension, scope))
	return filepath.Join(base, hash+".ndjson"), filepath.Join(base, hash+".meta.json")
}

// load returns every successfully fetched row for one scope.
func (st *magnetIndexStore) load(dimension, scope string) map[string]magnetExportRow {
	out := map[string]magnetExportRow{}
	if dimension == "" || scope == "" {
		return out
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	indexPath, _ := st.files(dimension, scope)
	if indexPath == "" {
		return out
	}
	file, err := os.Open(indexPath)
	if err != nil {
		return out
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry magnetIndexEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil || entry.ID == "" {
			// A torn tail line from a crash is ignored; earlier lines survive.
			continue
		}
		if strings.HasPrefix(entry.Row.Status, "error") {
			continue
		}
		out[entry.ID] = entry.Row
	}
	return out
}

// record appends one successful movie row to the scope index and refreshes the
// sidecar metadata so the UI can show how many movies are already done.
func (st *magnetIndexStore) record(dimension, scope, label, id string, row magnetExportRow) error {
	if dimension == "" || scope == "" || id == "" {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.baseDir() == "" {
		return nil
	}
	if err := os.MkdirAll(st.baseDir(), 0o700); err != nil {
		return err
	}
	indexPath, metaPath := st.files(dimension, scope)
	entry := magnetIndexEntry{ID: id, Row: row, UpdatedAt: time.Now().Format(time.RFC3339)}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(indexPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	meta, ok := st.meta[indexPath]
	if !ok {
		meta = magnetIndexMeta{Dimension: dimension, Scope: scope, Label: label, CreatedAt: now}
		if raw, readErr := os.ReadFile(metaPath); readErr == nil {
			_ = json.Unmarshal(raw, &meta)
		}
	}
	if meta.Dimension == "" {
		meta.Dimension = dimension
	}
	if meta.Scope == "" {
		meta.Scope = scope
	}
	if label != "" {
		meta.Label = label
	}
	if meta.CreatedAt == "" {
		meta.CreatedAt = now
	}
	meta.Count++
	meta.UpdatedAt = now
	st.meta[indexPath] = meta
	if encoded, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(metaPath, append(encoded, '\n'), 0o600)
	}
	return nil
}

// snapshot lists every persisted scope ordered by most recent update.
func (st *magnetIndexStore) snapshot() []magnetIndexView {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := []magnetIndexView{}
	base := st.baseDir()
	if base == "" {
		return out
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(base, entry.Name()))
		if err != nil {
			continue
		}
		var meta magnetIndexMeta
		if err := json.Unmarshal(raw, &meta); err != nil || meta.Dimension == "" {
			continue
		}
		// Count actual rows so the number stays truthful even if meta lagged.
		rows := 0
		if indexPath := strings.TrimSuffix(filepath.Join(base, entry.Name()), ".meta.json") + ".ndjson"; indexPath != "" {
			if ids := st.loadLocked(indexPath); ids > 0 {
				rows = ids
			}
		}
		if rows == 0 {
			rows = meta.Count
		}
		out = append(out, magnetIndexView{
			Dimension: meta.Dimension, Scope: meta.Scope, Label: meta.Label,
			Items: rows, UpdatedAt: meta.UpdatedAt, CreatedAt: meta.CreatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// loadLocked counts valid distinct ids in an index file without taking the lock.
func (st *magnetIndexStore) loadLocked(indexPath string) int {
	file, err := os.Open(indexPath)
	if err != nil {
		return 0
	}
	defer file.Close()
	seen := map[string]bool{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var entry magnetIndexEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err == nil && entry.ID != "" {
			seen[entry.ID] = true
		}
	}
	return len(seen)
}

// clear removes persisted rows for one scope, all scopes of a dimension, or
// everything when dimension is empty. It returns how many scopes were removed.
func (st *magnetIndexStore) clear(dimension, scope string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	base := st.baseDir()
	if base == "" {
		return 0
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return 0
	}
	if dimension == "" && scope == "" {
		removed := 0
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".meta.json") {
				removed++
			}
		}
		_ = os.RemoveAll(base)
		st.meta = map[string]magnetIndexMeta{}
		return removed
	}
	if scope == "" {
		removed := 0
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
				continue
			}
			metaPath := filepath.Join(base, entry.Name())
			raw, err := os.ReadFile(metaPath)
			if err != nil {
				continue
			}
			var meta magnetIndexMeta
			if json.Unmarshal(raw, &meta) != nil || meta.Dimension != dimension {
				continue
			}
			_ = os.Remove(metaPath)
			_ = os.Remove(strings.TrimSuffix(metaPath, ".meta.json") + ".ndjson")
			delete(st.meta, strings.TrimSuffix(metaPath, ".meta.json")+".ndjson")
			removed++
		}
		return removed
	}
	indexPath, metaPath := st.files(dimension, scope)
	removed := 0
	if _, err := os.Stat(metaPath); err == nil {
		removed = 1
	}
	_ = os.Remove(indexPath)
	_ = os.Remove(metaPath)
	delete(st.meta, indexPath)
	return removed
}
