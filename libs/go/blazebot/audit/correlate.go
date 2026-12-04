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

// claimKey scopes a claim to the channel its deletion happened in.
type claimKey struct {
	guildID, channelID string
}

// claim stands for a deleted message whose author is unknown, so whose audit
// entry cannot be matched by target.
type claim struct {
	stop func()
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
	// panicked is told of a panic in a waiter, which may be running on a timer
	// goroutine where nothing else would recover it.
	panicked func(value any)

	mu      sync.Mutex
	waiting map[auditKey][]*waiter
	held    map[auditKey][]heldEntry
	claims  map[claimKey][]*claim
	closed  bool
	running sync.WaitGroup
}

func newCorrelator(now func() time.Time, after func(time.Duration, func()) func(), panicked func(any)) *correlator {
	return &correlator{
		now: now, after: after, panicked: panicked,
		waiting: map[auditKey][]*waiter{}, held: map[auditKey][]heldEntry{},
		claims: map[claimKey][]*claim{},
	}
}

// track counts a callback about to run so that close waits for it, and returns
// the function to call when it has finished. Callers hold mu.
func (c *correlator) track() (finished func()) {
	// Adding after close would race its Wait. Nothing new can run on a timer
	// by then, only synchronously in an event handler.
	if c.closed {
		return func() {}
	}
	c.running.Add(1)
	return c.running.Done
}

func (c *correlator) settle(w *waiter, entry *discordgo.AuditLogEntry, finished func()) {
	defer finished()
	defer func() {
		if v := recover(); v != nil {
			c.panicked(v)
		}
	}()
	w.done(entry)
}

func anyEntry(*discordgo.AuditLogEntry) bool { return true }

// await calls done exactly once: with the matching entry, or with nil when
// none arrives within the window or the correlator is closed.
func (c *correlator) await(key auditKey, w *waiter) {
	if w.accepts == nil {
		w.accepts = anyEntry
	}
	c.mu.Lock()
	c.expire()
	for i, h := range c.held[key] {
		if w.accepts(h.entry) {
			c.held[key] = slices.Delete(c.held[key], i, i+1)
			finished := c.track()
			c.mu.Unlock()
			c.settle(w, h.entry, finished)
			return
		}
	}
	if c.closed {
		c.mu.Unlock()
		c.settle(w, nil, func() {})
		return
	}
	defer c.mu.Unlock()
	c.waiting[key] = append(c.waiting[key], w)
	w.stop = c.after(window, func() { c.timeout(key, w) })
}

func (c *correlator) timeout(key auditKey, w *waiter) {
	c.mu.Lock()
	i := slices.Index(c.waiting[key], w)
	if i < 0 {
		c.mu.Unlock()
		return
	}
	c.deleteWaiter(key, i)
	finished := c.track()
	c.mu.Unlock()
	c.settle(w, nil, finished)
}

// claim reserves the next unmatched message delete entry of the channel and
// discards it. Discord names the target of a delete by author, so an entry that
// belongs to a message with no known author would otherwise be credited to a
// later delete by the same author.
func (c *correlator) claim(guildID, channelID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	if c.closed {
		return
	}
	var (
		oldest   time.Time
		heldKey  auditKey
		heldAt   = -1
		inThisCh = func(e *discordgo.AuditLogEntry) bool { return e.Options != nil && e.Options.ChannelID == channelID }
	)
	for key, entries := range c.held {
		if key.guildID != guildID || key.action != discordgo.AuditLogActionMessageDelete {
			continue
		}
		for i, h := range entries {
			if inThisCh(h.entry) && (heldAt < 0 || h.at.Before(oldest)) {
				oldest, heldKey, heldAt = h.at, key, i
			}
		}
	}
	if heldAt >= 0 {
		c.held[heldKey] = slices.Delete(c.held[heldKey], heldAt, heldAt+1)
		if len(c.held[heldKey]) == 0 {
			delete(c.held, heldKey)
		}
		return
	}
	key := claimKey{guildID, channelID}
	cl := &claim{}
	c.claims[key] = append(c.claims[key], cl)
	cl.stop = c.after(window, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.dropClaim(key, cl)
	})
}

// dropClaim removes cl and reports whether it was still there. Callers hold mu.
func (c *correlator) dropClaim(key claimKey, cl *claim) bool {
	i := slices.Index(c.claims[key], cl)
	if i < 0 {
		return false
	}
	c.claims[key] = slices.Delete(c.claims[key], i, i+1)
	if len(c.claims[key]) == 0 {
		delete(c.claims, key)
	}
	return true
}

// observe hands entry to the event waiting for it, or keeps it for one that
// has not arrived yet. A message delete that several events could own, or that
// an unattributable delete claimed, names no executor: the wrong one is worse.
func (c *correlator) observe(guildID string, entry *discordgo.AuditLogEntry) {
	key := auditKey{guildID: guildID, action: *entry.ActionType, target: entry.TargetID}
	isDelete := key.action == discordgo.AuditLogActionMessageDelete
	c.mu.Lock()
	c.expire()
	var accepted []*waiter
	for _, w := range c.waiting[key] {
		if w.accepts(entry) {
			accepted = append(accepted, w)
		}
	}
	var claimed *claim
	if isDelete && entry.Options != nil {
		ck := claimKey{guildID, entry.Options.ChannelID}
		if cs := c.claims[ck]; len(cs) > 0 {
			claimed = cs[0]
			c.dropClaim(ck, claimed)
		}
	}
	if len(accepted) == 0 && claimed == nil {
		c.held[key] = append(c.held[key], heldEntry{entry: entry, at: c.now()})
		c.mu.Unlock()
		return
	}
	if claimed != nil || (isDelete && len(accepted) > 1) {
		entry = nil
	}
	finished := make([]func(), len(accepted))
	for i, w := range accepted {
		c.deleteWaiter(key, slices.Index(c.waiting[key], w))
		finished[i] = c.track()
	}
	c.mu.Unlock()
	if claimed != nil {
		claimed.stop()
	}
	for i, w := range accepted {
		w.stop()
		c.settle(w, entry, finished[i])
	}
}

// close settles every waiting event without an executor, makes later ones
// settle at once, and returns when no callback is still running.
func (c *correlator) close() {
	c.mu.Lock()
	c.closed = true
	var all []*waiter
	for _, ws := range c.waiting {
		all = append(all, ws...)
	}
	clear(c.waiting)
	var claims []*claim
	for _, cs := range c.claims {
		claims = append(claims, cs...)
	}
	clear(c.claims)
	c.mu.Unlock()
	for _, cl := range claims {
		cl.stop()
	}
	for _, w := range all {
		w.stop()
		c.settle(w, nil, func() {})
	}
	c.running.Wait()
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
