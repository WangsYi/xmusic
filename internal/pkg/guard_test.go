package pkg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestTrafficGuard_CircuitBreakerBackoffAndReset(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	g := NewTrafficGuard(GuardOptions{
		MaxConcurrency: 2,
		SearchRPS:      100,
		ReplyRPS:       100,
		MetaRPS:        100,
		StreamRPS:      100,
		NowFn:          func() time.Time { return now },
	})

	// Normal acquire succeeds and counts request.
	rel, err := g.Acquire(context.Background(), "meta")
	if err != nil {
		t.Fatalf("unexpected acquire err: %v", err)
	}
	rel()
	if st := g.Status(); st.RequestsLastHour != 1 || st.CircuitOpen {
		t.Fatalf("unexpected status: %+v", st)
	}

	// Exponential backoff: 5m -> 15m -> 30m -> 60m.
	wants := []time.Duration{5 * time.Minute, 15 * time.Minute, 30 * time.Minute, 60 * time.Minute}
	for i, want := range wants {
		ce := g.RecordRisk(-412, "precondition failed")
		if ce.RetryAfter != want {
			t.Fatalf("hit %d: got cooldown %v want %v", i+1, ce.RetryAfter, want)
		}
	}

	// While open, Acquire fails immediately with ErrCircuitOpen.
	if _, err := g.Acquire(context.Background(), "search"); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}

	// Rolling window prunes requests older than 1 hour.
	now = now.Add(61 * time.Minute)
	if st := g.Status(); st.CircuitOpen || st.RequestsLastHour != 0 {
		t.Fatalf("expected expired cooldown and pruned requests, got %+v", st)
	}

	// Reset reopens immediately even during active cooldown.
	g.RecordRisk(-352, "risk check")
	if !g.IsOpen() {
		t.Fatalf("expected circuit open")
	}
	g.Reset()
	if g.IsOpen() {
		t.Fatalf("expected circuit closed after reset")
	}
}

func TestThrottledReader(t *testing.T) {
	data := bytes.Repeat([]byte("a"), 64*1024) // 64 KB
	r := NewThrottledReader(bytes.NewReader(data), 512) // 512 KB/s -> ~125ms
	start := time.Now()
	out, err := io.ReadAll(r)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if len(out) != len(data) {
		t.Fatalf("length mismatch: got %d want %d", len(out), len(data))
	}
	if elapsed < 80*time.Millisecond {
		t.Fatalf("expected throttling delay >= 80ms, got %v", elapsed)
	}
}
