package pkg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

var ErrCircuitOpen = errors.New("upstream circuit breaker is open")

// CircuitOpenError is returned when an upstream source is in risk-control cooldown.
type CircuitOpenError struct {
	RetryAfter time.Duration
	RiskCode   int
	Reason     string
}

func (e *CircuitOpenError) Error() string {
	secs := int(e.RetryAfter.Seconds())
	if secs < 1 {
		secs = 1
	}
	if e.RiskCode != 0 {
		return fmt.Sprintf("触发 B 站风控保护 (code=%d: %s)，已自动熔断冷却 %d 秒", e.RiskCode, e.Reason, secs)
	}
	return fmt.Sprintf("B 站风控熔断冷却中，剩余 %d 秒（%s）", secs, e.Reason)
}

func (e *CircuitOpenError) Is(target error) bool {
	return target == ErrCircuitOpen
}

type GuardStatus struct {
	CircuitOpen      bool   `json:"circuit_open"`
	CooldownUntil    int64  `json:"cooldown_until"`
	RemainingSec     int    `json:"remaining_sec"`
	ConsecutiveHits  int    `json:"consecutive_hits"`
	LastRiskCode     int    `json:"last_risk_code"`
	LastRiskMsg      string `json:"last_risk_msg"`
	RequestsLastHour int    `json:"requests_last_hour"`
	MaxConcurrency   int    `json:"max_concurrency"`
}

type GuardOptions struct {
	MaxConcurrency int
	SearchRPS      float64
	ReplyRPS       float64
	MetaRPS        float64
	StreamRPS      float64
	NowFn          func() time.Time
}

// TrafficGuard enforces concurrency caps, per-category pacing, rolling request stats,
// and an exponential-backoff circuit breaker against upstream risk control.
type TrafficGuard struct {
	sem            chan struct{}
	maxConcurrency int
	limiters       map[string]*RateLimiter
	nowFn          func() time.Time

	mu              sync.Mutex
	cooldownUntil   time.Time
	consecutiveHits int
	lastRiskCode    int
	lastRiskMsg     string
	reqTimes        []time.Time
}

func NewTrafficGuard(opt GuardOptions) *TrafficGuard {
	if opt.MaxConcurrency <= 0 {
		opt.MaxConcurrency = 2
	}
	if opt.SearchRPS <= 0 {
		opt.SearchRPS = 0.5
	}
	if opt.ReplyRPS <= 0 {
		opt.ReplyRPS = 0.4
	}
	if opt.MetaRPS <= 0 {
		opt.MetaRPS = 1.0
	}
	if opt.StreamRPS <= 0 {
		opt.StreamRPS = 1.5
	}
	if opt.NowFn == nil {
		opt.NowFn = time.Now
	}

	return &TrafficGuard{
		sem:            make(chan struct{}, opt.MaxConcurrency),
		maxConcurrency: opt.MaxConcurrency,
		nowFn:          opt.NowFn,
		limiters: map[string]*RateLimiter{
			"search": NewRateLimiter(opt.SearchRPS, 700*time.Millisecond),
			"reply":  NewRateLimiter(opt.ReplyRPS, 1000*time.Millisecond),
			"meta":   NewRateLimiter(opt.MetaRPS, 500*time.Millisecond),
			"stream": NewRateLimiter(opt.StreamRPS, 300*time.Millisecond),
		},
	}
}

func cooldownForHit(hits int) time.Duration {
	switch {
	case hits <= 1:
		return 5 * time.Minute
	case hits == 2:
		return 15 * time.Minute
	case hits == 3:
		return 30 * time.Minute
	default:
		return 60 * time.Minute
	}
}

// Acquire checks the circuit breaker, waits for a concurrency slot and category rate limiter,
// and records the request timestamp in the rolling 1-hour window.
func (g *TrafficGuard) Acquire(ctx context.Context, category string) (func(), error) {
	if err := g.checkOpen(); err != nil {
		return nil, err
	}

	select {
	case g.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	limiter, ok := g.limiters[category]
	if !ok {
		limiter = g.limiters["meta"]
	}
	if err := limiter.Wait(ctx); err != nil {
		<-g.sem
		return nil, err
	}

	// Re-check after waiting in case another request tripped the circuit breaker.
	if err := g.checkOpen(); err != nil {
		<-g.sem
		return nil, err
	}

	g.recordRequest()
	return func() { <-g.sem }, nil
}

func (g *TrafficGuard) checkOpen() error {
	now := g.nowFn()
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.cooldownUntil) {
		return &CircuitOpenError{
			RetryAfter: g.cooldownUntil.Sub(now),
			RiskCode:   g.lastRiskCode,
			Reason:     g.lastRiskMsg,
		}
	}
	return nil
}

func (g *TrafficGuard) recordRequest() {
	now := g.nowFn()
	cutoff := now.Add(-time.Hour)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.reqTimes = append(g.reqTimes, now)
	g.pruneReqTimesLocked(cutoff)
}

func (g *TrafficGuard) pruneReqTimesLocked(cutoff time.Time) {
	i := 0
	for i < len(g.reqTimes) && g.reqTimes[i].Before(cutoff) {
		i++
	}
	if i > 0 {
		g.reqTimes = append(g.reqTimes[:0], g.reqTimes[i:]...)
	}
}

// RecordRisk opens the circuit breaker with exponential backoff: 5m -> 15m -> 30m -> 60m.
func (g *TrafficGuard) RecordRisk(code int, msg string) *CircuitOpenError {
	now := g.nowFn()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.consecutiveHits++
	dur := cooldownForHit(g.consecutiveHits)
	g.cooldownUntil = now.Add(dur)
	g.lastRiskCode = code
	g.lastRiskMsg = msg
	return &CircuitOpenError{
		RetryAfter: dur,
		RiskCode:   code,
		Reason:     msg,
	}
}

// RecordSuccess clears consecutive risk hits when the circuit is closed.
func (g *TrafficGuard) RecordSuccess() {
	now := g.nowFn()
	g.mu.Lock()
	defer g.mu.Unlock()
	if !now.Before(g.cooldownUntil) {
		g.consecutiveHits = 0
	}
}

func (g *TrafficGuard) IsOpen() bool {
	return g.checkOpen() != nil
}

func (g *TrafficGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cooldownUntil = time.Time{}
	g.consecutiveHits = 0
	g.lastRiskCode = 0
	g.lastRiskMsg = ""
}

func (g *TrafficGuard) Status() GuardStatus {
	now := g.nowFn()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneReqTimesLocked(now.Add(-time.Hour))

	open := now.Before(g.cooldownUntil)
	rem := 0
	untilMS := int64(0)
	if open {
		rem = int(g.cooldownUntil.Sub(now).Seconds())
		if rem < 1 {
			rem = 1
		}
		untilMS = g.cooldownUntil.UTC().UnixMilli()
	}

	return GuardStatus{
		CircuitOpen:      open,
		CooldownUntil:    untilMS,
		RemainingSec:     rem,
		ConsecutiveHits:  g.consecutiveHits,
		LastRiskCode:     g.lastRiskCode,
		LastRiskMsg:      g.lastRiskMsg,
		RequestsLastHour: len(g.reqTimes),
		MaxConcurrency:   g.maxConcurrency,
	}
}

// ThrottledReader paces reads to stay at or below kbps (KB/s).
type ThrottledReader struct {
	r           io.Reader
	bytesPerSec float64
	start       time.Time
	readBytes   int64
}

func NewThrottledReader(r io.Reader, kbps int64) io.Reader {
	if kbps <= 0 {
		return r
	}
	return &ThrottledReader{
		r:           r,
		bytesPerSec: float64(kbps) * 1024.0,
		start:       time.Now(),
	}
}

func (t *ThrottledReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		t.readBytes += int64(n)
		expected := time.Duration(float64(t.readBytes) / t.bytesPerSec * float64(time.Second))
		elapsed := time.Since(t.start)
		if expected > elapsed {
			time.Sleep(expected - elapsed)
		}
	}
	return n, err
}
