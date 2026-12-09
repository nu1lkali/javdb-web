package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/nu1lkali/javdb-web/internal/config/paths"
)

// crawlStateVersion guards the on-disk format. A file written by an older build
// is discarded rather than half-read, because a wrong shape would silently
// disable incremental collection.
const crawlStateVersion = 1

// crawlSeenLimit caps how many IDs one scope remembers. A crawl that keeps
// growing forever would turn the state file (and every read of it) into a
// liability, so old entries are dropped once the cap is passed.
const crawlSeenLimit = 200000

// crawlScopeState is the incremental memory of one crawl scope. A scope is one
// dimension plus the parameters that define its result set (a list id, an actor
// id, a zone/period pair), so two runs of the same list share history while
// different lists stay independent.
type crawlScopeState struct {
	Dimension string            `json:"dimension"`
	Scope     string            `json:"scope"`
	Label     string            `json:"label"`
	Seen      map[string]string `json:"seen"` // item id -> number/title, for display
	Order     []string          `json:"order"`
	Runs      int               `json:"runs"`
	Items     int               `json:"items"`
	UpdatedAt string            `json:"updated_at"`
	CreatedAt string            `json:"created_at"`
}

type crawlStateFile struct {
	Version int                         `json:"version"`
	Scopes  map[string]*crawlScopeState `json:"scopes"`
}

// crawlStateStore persists what each scope has already collected. It is a plain
// file under the app directory: no database, readable by hand, and safe to
// delete to force a full re-collection.
type crawlStateStore struct {
	mu   sync.Mutex
	path string
	data crawlStateFile
	// loaded is false until the first read, so a long-running server picks up
	// edits made while it was idle instead of keeping a startup snapshot.
	loaded bool
}

func newCrawlStateStore() *crawlStateStore {
	return &crawlStateStore{data: crawlStateFile{Version: crawlStateVersion, Scopes: map[string]*crawlScopeState{}}}
}

func (st *crawlStateStore) filePath() string {
	if st.path != "" {
		return st.path
	}
	dir, err := paths.EnsureDir()
	if err != nil {
		return ""
	}
	st.path = filepath.Join(dir, "crawl-state.json")
	return st.path
}

// loadLocked reads the file once. A malformed file resets the state instead of
// returning an error: incremental collection is an optimization, and refusing to
// crawl because a cache file is corrupt would be worse than starting over.
func (st *crawlStateStore) loadLocked() {
	if st.loaded {
		return
	}
	st.loaded = true
	path := st.filePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var f crawlStateFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != crawlStateVersion || f.Scopes == nil {
		return
	}
	st.data = f
}

func (st *crawlStateStore) saveLocked() {
	path := st.filePath()
	if path == "" {
		return
	}
	raw, err := json.MarshalIndent(st.data, "", "  ")
	if err != nil {
		return
	}
	// Write then rename: a crash mid-write must not leave a truncated file that
	// would lose the history of every scope.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// seen returns the IDs already collected in a scope. The returned map is a copy
// so a caller cannot mutate shared state.
func (st *crawlStateStore) seen(dimension, scope string) map[string]bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked()
	out := map[string]bool{}
	if s := st.data.Scopes[crawlScopeKey(dimension, scope)]; s != nil {
		for id := range s.Seen {
			out[id] = true
		}
	}
	return out
}

// mark records items as collected. Only called after a run actually produced
// its result, so a canceled or failed crawl does not consume the next run's
// "new" items.
func (st *crawlStateStore) mark(dimension, scope, label string, items []crawlItem) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked()
	key := crawlScopeKey(dimension, scope)
	s := st.data.Scopes[key]
	if s == nil {
		s = &crawlScopeState{
			Dimension: dimension, Scope: scope, Label: label,
			Seen: map[string]string{}, CreatedAt: time.Now().Format(time.RFC3339),
		}
		st.data.Scopes[key] = s
	}
	if label != "" {
		s.Label = label
	}
	added := 0
	for _, it := range items {
		if it.ID == "" {
			continue
		}
		if _, ok := s.Seen[it.ID]; ok {
			continue
		}
		s.Seen[it.ID] = it.Number
		s.Order = append(s.Order, it.ID)
		added++
	}
	if len(s.Order) > crawlSeenLimit {
		drop := len(s.Order) - crawlSeenLimit
		for _, id := range s.Order[:drop] {
			delete(s.Seen, id)
		}
		s.Order = append([]string(nil), s.Order[drop:]...)
	}
	s.Runs++
	s.Items = len(s.Seen)
	s.UpdatedAt = time.Now().Format(time.RFC3339)
	st.saveLocked()
	return added
}

// reset clears one scope, or every scope when dimension is empty.
func (st *crawlStateStore) reset(dimension, scope string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked()
	if dimension == "" {
		n := len(st.data.Scopes)
		st.data.Scopes = map[string]*crawlScopeState{}
		st.saveLocked()
		return n
	}
	if scope == "" {
		n := 0
		for k, s := range st.data.Scopes {
			if s.Dimension == dimension {
				delete(st.data.Scopes, k)
				n++
			}
		}
		st.saveLocked()
		return n
	}
	key := crawlScopeKey(dimension, scope)
	if _, ok := st.data.Scopes[key]; ok {
		delete(st.data.Scopes, key)
		st.saveLocked()
		return 1
	}
	return 0
}

// snapshot returns every scope ordered by most recently updated, so the UI can
// show crawl progress without paging through the file.
func (st *crawlStateStore) snapshot() []crawlScopeView {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.loadLocked()
	out := make([]crawlScopeView, 0, len(st.data.Scopes))
	for _, s := range st.data.Scopes {
		out = append(out, crawlScopeView{
			Dimension: s.Dimension, Scope: s.Scope, Label: s.Label,
			Items: len(s.Seen), Runs: s.Runs,
			UpdatedAt: s.UpdatedAt, CreatedAt: s.CreatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// crawlScopeView is the client-facing shape of one scope.
type crawlScopeView struct {
	Dimension string `json:"dimension"`
	Scope     string `json:"scope"`
	Label     string `json:"label"`
	Items     int    `json:"items"`
	Runs      int    `json:"runs"`
	UpdatedAt string `json:"updated_at"`
	CreatedAt string `json:"created_at"`
}

func crawlScopeKey(dimension, scope string) string {
	if scope == "" {
		return dimension
	}
	return dimension + "|" + scope
}
