package main

import (
	"sync"
	"time"
)

// limiter enforces one channel-wide and one per-viewer cooldown. State is in
// memory, which is correct only while a single replica runs.
type limiter struct {
	mu         sync.Mutex
	now        func() time.Time
	global     time.Duration
	perUser    time.Duration
	lastGlobal time.Time
	lastUser   map[string]time.Time
}

func newLimiter(global, perUser time.Duration) *limiter {
	return &limiter{now: time.Now, global: global, perUser: perUser, lastUser: map[string]time.Time{}}
}

// allow reports whether user may clip now, and starts both cooldowns if so.
// A refused call never extends a cooldown.
func (l *limiter) allow(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastGlobal) < l.global {
		return false
	}
	if last, ok := l.lastUser[user]; ok && now.Sub(last) < l.perUser {
		return false
	}
	l.lastGlobal = now
	l.lastUser[user] = now
	l.prune(now)
	return true
}

// prune bounds memory: the set of viewers is attacker-influenced.
func (l *limiter) prune(now time.Time) {
	if len(l.lastUser) < 1024 {
		return
	}
	for u, t := range l.lastUser {
		if now.Sub(t) > l.perUser {
			delete(l.lastUser, u)
		}
	}
}
