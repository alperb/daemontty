package api

import (
	"sync"
	"time"
)

// The global cap stops a password spray spread over many IPs.
type loginLimiter struct {
	mu     sync.Mutex
	now    func() time.Time
	byIP   map[string]*window
	global window
}

type window struct {
	count int
	reset time.Time
}

const (
	DURATION_LOGIN_WINDOW               = 15 * time.Minute
	COUNT_LOGIN_FAILURES_PER_IP_MAXIMUM = 10
	COUNT_LOGIN_FAILURES_GLOBAL_MAXIMUM = 100
)

func newLoginLimiter(now func() time.Time) *loginLimiter {
	return &loginLimiter{now: now, byIP: map[string]*window{}}
}

func (w *window) expired(now time.Time) bool { return !now.Before(w.reset) }

func (l *loginLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.global.expired(now) && l.global.count >= COUNT_LOGIN_FAILURES_GLOBAL_MAXIMUM {
		return false
	}
	w, ok := l.byIP[ip]
	return !ok || w.expired(now) || w.count < COUNT_LOGIN_FAILURES_PER_IP_MAXIMUM
}

func (l *loginLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.global.expired(now) {
		l.global = window{reset: now.Add(DURATION_LOGIN_WINDOW)}
	}
	l.global.count++
	w, ok := l.byIP[ip]
	if !ok || w.expired(now) {
		w = &window{reset: now.Add(DURATION_LOGIN_WINDOW)}
		l.byIP[ip] = w
	}
	w.count++
	for k, v := range l.byIP {
		if v.expired(now) {
			delete(l.byIP, k)
		}
	}
}
