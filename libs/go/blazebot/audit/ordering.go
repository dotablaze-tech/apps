package audit

import (
	"hash/maphash"
	"sync"
	"time"
)

// discordgo runs every event's handlers on their own goroutine, so a message's
// create, update and delete can be handled in any order or all at once.

// keyLock serialises work per key. Keys share a fixed set of locks, so it never
// grows; never hold two at once.
type keyLock struct {
	seed  maphash.Seed
	locks [64]sync.Mutex
}

func newKeyLock() *keyLock { return &keyLock{seed: maphash.MakeSeed()} }

func (k *keyLock) lock(key string) (unlock func()) {
	l := &k.locks[maphash.String(k.seed, key)%uint64(len(k.locks))]
	l.Lock()
	return l.Unlock
}

const (
	// tombstoneTTL is how long after a delete its late create or update is
	// still recognised.
	tombstoneTTL   = time.Minute
	tombstoneLimit = 10000
)

type tombstone struct {
	id string
	at time.Time
}

// tombstones remembers recently deleted messages.
type tombstones struct {
	mu    sync.Mutex
	at    map[string]time.Time
	order []tombstone
}

func (t *tombstones) add(id string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.at == nil {
		t.at = map[string]time.Time{}
	}
	t.at[id] = now
	t.order = append(t.order, tombstone{id: id, at: now})
	for len(t.order) > tombstoneLimit || now.Sub(t.order[0].at) > tombstoneTTL {
		oldest := t.order[0]
		t.order = t.order[1:]
		if t.at[oldest.id].Equal(oldest.at) {
			delete(t.at, oldest.id)
		}
	}
}

func (t *tombstones) has(id string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	at, ok := t.at[id]
	return ok && now.Sub(at) <= tombstoneTTL
}
