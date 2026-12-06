package session

import (
	"testing"

	"github.com/FlanChanXwO/javdb-cli/internal/storage/auth"
)

// newPoolTestClient builds a client that never reaches the network: a sibling
// only assembles an SDK client, it does not connect.
func newPoolTestClient(t *testing.T, token string) *Client {
	t.Helper()
	c, err := (&Client{route: route{baseURL: "http://127.0.0.1:1"}}).sibling(token)
	if err != nil {
		t.Fatalf("build test client: %v", err)
	}
	return c
}

func TestPoolRotatesEveryAccount(t *testing.T) {
	primary := newPoolTestClient(t, "token-a")
	pool := NewPool(primary, []auth.Account{
		{UserID: 2, Username: "b", Token: "token-b"},
		{UserID: 3, Username: "c", Token: "token-c"},
	})
	if got := pool.Len(); got != 3 {
		t.Fatalf("pool size = %d, want 3", got)
	}
	seen := map[*Client]int{}
	for i := 0; i < 6; i++ {
		c := pool.Next()
		if c == nil {
			t.Fatal("Next returned nil")
		}
		seen[c]++
	}
	// Two full rounds: every account must be used exactly twice, otherwise the
	// rotation would still concentrate load on one account.
	if len(seen) != 3 {
		t.Fatalf("visited %d clients, want 3", len(seen))
	}
	for c, n := range seen {
		if n != 2 {
			t.Fatalf("client %p used %d times in 6 picks, want 2", c, n)
		}
	}
}

func TestPoolSkipsCoolingAccount(t *testing.T) {
	primary := newPoolTestClient(t, "token-a")
	second := &auth.Account{UserID: 2, Username: "b", Token: "token-b"}
	pool := NewPool(primary, []auth.Account{*second})
	if pool.Len() != 2 {
		t.Fatalf("pool size = %d, want 2", pool.Len())
	}
	// Find the sibling and park it.
	var doomed *Client
	for i := 0; i < 2; i++ {
		if c := pool.Next(); c != primary {
			doomed = c
		}
	}
	if doomed == nil {
		t.Fatal("second account never selected")
	}
	pool.Cool(doomed)
	for i := 0; i < 4; i++ {
		if c := pool.Next(); c == doomed {
			t.Fatal("cooled-down account was selected again")
		}
	}
}

func TestPoolIgnoresAccountsWithoutToken(t *testing.T) {
	primary := newPoolTestClient(t, "token-a")
	pool := NewPool(primary, []auth.Account{
		{UserID: 2, Username: "no-token"},
		{UserID: 0, Username: "no-id", Token: "x"},
	})
	if got := pool.Len(); got != 1 {
		t.Fatalf("pool size = %d, want 1", got)
	}
	if c := pool.Next(); c != primary {
		t.Fatal("Next did not fall back to the primary client")
	}
}

func TestNilPoolFallsBack(t *testing.T) {
	var p *Pool
	if c := p.Next(); c != nil {
		t.Fatal("nil pool returned a client")
	}
	if n := p.Len(); n != 0 {
		t.Fatalf("nil pool Len = %d, want 0", n)
	}
	p.Cool(nil) // must not panic
}
