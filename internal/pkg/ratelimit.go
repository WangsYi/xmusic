package pkg

import (
	"context"
	"math/rand"
	"sync"
	"time"
)

// RateLimiter is a spacing limiter with optional random jitter.
type RateLimiter struct {
	mu          sync.Mutex
	minInterval time.Duration
	maxJitter   time.Duration
	nextAllowed time.Time
}

func NewRateLimiter(rps float64, maxJitter time.Duration) *RateLimiter {
	if rps <= 0 {
		rps = 2.0
	}
	return &RateLimiter{
		minInterval: time.Duration(float64(time.Second) / rps),
		maxJitter:   maxJitter,
	}
}

func (l *RateLimiter) Wait(ctx context.Context) error {
	l.mu.Lock()
	now := time.Now()
	waitUntil := l.nextAllowed
	if waitUntil.Before(now) {
		waitUntil = now
	}
	jitter := time.Duration(0)
	if l.maxJitter > 0 {
		jitter = time.Duration(rand.Int63n(int64(l.maxJitter)))
	}
	l.nextAllowed = waitUntil.Add(l.minInterval + jitter)
	delay := time.Until(waitUntil)
	l.mu.Unlock()

	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
