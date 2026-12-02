package audit

import (
	"slices"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// window is how far apart a gateway event and its audit log entry may arrive.
const window = 5 * time.Second

type auditKey struct {
	guildID string
	action  discordgo.AuditLogAction
	target  string
}

type waiter struct {
	accepts func(*discordgo.AuditLogEntry) bool
	done    func(*discordgo.AuditLogEntry)
	stop    func()
}

type heldEntry struct {
	entry *discordgo.AuditLogEntry
	at    time.Time
}

// correlator pairs gateway events with audit log entries, which arrive
// separately and in either order. Each entry names at most one event.
type correlator struct {
	now   func() time.Time
	after func(time.Duration, func()) func()

	mu      sync.Mutex
	waiting map[auditKey][]*waiter
	held    map[auditKey][]heldEntry
}

func newCorrelator(now func() time.Time, after func(time.Duration, func()) func()) *correlator {
	return &correlator{now: now, after: after, waiting: map[auditKey][]*waiter{}, held: map[auditKey][]heldEntry{}}
}

func anyEntry(*discordgo.AuditLogEntry) bool { return true }

// await calls done exactly once: with the matching entry, or with nil when
// none arrives within the window.
func (c *correlator) await(key auditKey, w *waiter) {
	if w.accepts == nil {
		w.accepts = anyEntry
	}
	c.mu.Lock()
	c.expire()
	for i, h := range c.held[key] {
		if w.accepts(h.entry) {
			c.held[key] = slices.Delete(c.held[key], i, i+1)
			c.mu.Unlock()
			w.done(h.entry)
			return
		}
	}
	defer c.mu.Unlock()
	c.waiting[key] = append(c.waiting[key], w)
	w.stop = c.after(window, func() {
		if c.remove(key, w) {
			w.done(nil)
		}
	})
}

// observe hands entry to the event waiting for it, or keeps it for one that
// has not arrived yet.
func (c *correlator) observe(guildID string, entry *discordgo.AuditLogEntry) {
	key := auditKey{guildID: guildID, action: *entry.ActionType, target: entry.TargetID}
	c.mu.Lock()
	c.expire()
	match := slices.IndexFunc(c.waiting[key], func(w *waiter) bool { return w.accepts(entry) })
	if match < 0 {
		c.held[key] = append(c.held[key], heldEntry{entry: entry, at: c.now()})
		c.mu.Unlock()
		return
	}
	w := c.waiting[key][match]
	c.deleteWaiter(key, match)
	c.mu.Unlock()
	w.stop()
	w.done(entry)
}

// flush settles every waiting event without an executor.
func (c *correlator) flush() {
	c.mu.Lock()
	var all []*waiter
	for _, ws := range c.waiting {
		all = append(all, ws...)
	}
	clear(c.waiting)
	c.mu.Unlock()
	for _, w := range all {
		w.stop()
		w.done(nil)
	}
}

func (c *correlator) remove(key auditKey, w *waiter) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.Index(c.waiting[key], w)
	if i < 0 {
		return false
	}
	c.deleteWaiter(key, i)
	return true
}

// deleteWaiter removes the i-th waiter of key. Callers hold mu.
func (c *correlator) deleteWaiter(key auditKey, i int) {
	c.waiting[key] = slices.Delete(c.waiting[key], i, i+1)
	if len(c.waiting[key]) == 0 {
		delete(c.waiting, key)
	}
}

// expire drops held entries older than the window. Callers hold mu.
func (c *correlator) expire() {
	cutoff := c.now().Add(-window)
	for key, entries := range c.held {
		entries = slices.DeleteFunc(entries, func(h heldEntry) bool { return h.at.Before(cutoff) })
		if len(entries) == 0 {
			delete(c.held, key)
			continue
		}
		c.held[key] = entries
	}
}
