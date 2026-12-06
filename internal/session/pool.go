package session

import (
	"sync"
	"time"

	"github.com/FlanChanXwO/javdb-cli/internal/storage/auth"
)

// poolCooldown is how long an account is skipped after upstream rejected its
// token. Long enough to stop wasting requests, short enough that a fixed token
// comes back automatically.
const poolCooldown = 10 * time.Minute

// Pool spreads public read requests over every stored account.
//
// JavDB rate-limits per account, so a crawl that always used one account looked
// like a scraper no matter how polite the pacing was. Requests that carry no
// personal data (search, browse, detail, magnets, comments, ...) are therefore
// handed to a different account each time, which divides the per-account rate by
// the number of accounts. Account-bound data (watch list, favourites, marks)
// deliberately keeps using the primary client.
type Pool struct {
	mu      sync.Mutex
	clients []*Client
	next    int
	// cool is keyed by client, not by account id: a client is the unit that
	// actually carries a token, and this keeps the lookup independent of the
	// client's own (mutable) account state.
	cool map[*Client]time.Time
}

// NewPool builds one client per stored account. The primary client is reused for
// its own account instead of being duplicated. Accounts without a token, and
// clients that fail to build, are skipped: a broken entry must not disable the
// whole rotation.
func NewPool(primary *Client, accounts []auth.Account) *Pool {
	p := &Pool{cool: map[*Client]time.Time{}}
	if primary == nil {
		return p
	}
	primaryID := primary.AccountUserID()
	p.clients = append(p.clients, primary)
	for _, acc := range accounts {
		if acc.UserID == 0 || acc.UserID == primaryID || acc.Token == "" {
			continue
		}
		c, err := primary.ForAccount(acc)
		if err != nil {
			continue
		}
		p.clients = append(p.clients, c)
	}
	return p
}

// Next returns the client for the next public read, rotating round-robin and
// skipping accounts whose token was just rejected. When every account is
// cooling down the oldest turn is taken rather than failing the request.
func (p *Pool) Next() *Client {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.clients) == 0 {
		return nil
	}
	now := time.Now()
	for i := 0; i < len(p.clients); i++ {
		idx := (p.next + i) % len(p.clients)
		if until, ok := p.cool[p.clients[idx]]; ok && now.Before(until) {
			continue
		}
		p.next = (idx + 1) % len(p.clients)
		return p.clients[idx]
	}
	idx := p.next % len(p.clients)
	p.next = (idx + 1) % len(p.clients)
	return p.clients[idx]
}

// Cool marks the account behind c as unusable for a while. Called when upstream
// rejected its token, so the next request goes to a different account instead of
// burning another attempt on the same dead one.
func (p *Pool) Cool(c *Client) {
	if p == nil || c == nil {
		return
	}
	p.mu.Lock()
	p.cool[c] = time.Now().Add(poolCooldown)
	p.mu.Unlock()
}

// Len reports how many accounts take part in the rotation.
func (p *Pool) Len() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.clients)
}
