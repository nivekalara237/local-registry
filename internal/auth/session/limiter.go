package session

import (
	"sync"
	"time"
)

const (
	// maxLoginFailures failed logins within loginFailureWindow block the key.
	maxLoginFailures   = 5
	loginFailureWindow = time.Minute
	// firstBlock is the first wait once blocked; it doubles at each new block, up to maxBlock.
	firstBlock = time.Minute
	maxBlock   = 15 * time.Minute
)

// LoginLimiter slows down password guessing on the login route: after 5 failures within a
// minute for one key (client address and user name), the key is blocked for 1 min, then 2, 4…
// up to 15 min at each new series of failures. A success forgets the key. Safe for concurrent use.
type LoginLimiter struct {
	// now is the clock; tests replace it.
	now func() time.Time

	mu       sync.Mutex
	failures map[string]*loginFailures
}

// loginFailures are the recent failures of one key.
type loginFailures struct {
	count        int       // failures since windowStart
	windowStart  time.Time // start of the current one-minute window
	blocks       int       // how many times the key was blocked: the wait doubles each time
	blockedUntil time.Time
}

// NewLoginLimiter returns a limiter that knows no failure yet.
func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{now: time.Now, failures: map[string]*loginFailures{}}
}

// Wait returns how long key must wait before trying again; 0 when it may try now.
func (l *LoginLimiter) Wait(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	failures, ok := l.failures[key]
	if !ok {
		return 0
	}
	if wait := failures.blockedUntil.Sub(l.now()); wait > 0 {
		return wait
	}
	return 0
}

// Fail records a failed login of key, and blocks it at the 5th failure of a minute.
func (l *LoginLimiter) Fail(key string) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	failures, ok := l.failures[key]
	if !ok {
		failures = &loginFailures{windowStart: now}
		l.failures[key] = failures
	}
	if now.Sub(failures.windowStart) >= loginFailureWindow {
		failures.count, failures.windowStart = 0, now
	}
	failures.count++
	if failures.count < maxLoginFailures {
		return
	}
	block := firstBlock << failures.blocks
	if block <= 0 || block > maxBlock {
		block = maxBlock
	}
	failures.blocks++
	failures.blockedUntil = now.Add(block)
	failures.count, failures.windowStart = 0, now
}

// Succeed forgets the failures of key.
func (l *LoginLimiter) Succeed(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

// Purge forgets the keys neither blocked nor failing for the longest wait.
func (l *LoginLimiter) Purge() {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, failures := range l.failures {
		if now.After(failures.blockedUntil.Add(maxBlock)) && now.Sub(failures.windowStart) > maxBlock {
			delete(l.failures, key)
		}
	}
}
