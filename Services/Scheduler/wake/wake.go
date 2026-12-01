// Package wake holds the durable due-time loop pieces shared by the
// Scheduler and the Responsibility engine: failure backoff ladder, online
// probe, and a non-blocking poke. The database is always the source of truth;
// the timer is only a convenience sleep.
package wake

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const (
	// MaxSleep caps any sleep; the DB is truth, a long timer is never trusted.
	MaxSleep = 60 * time.Second
	// OfflineRetry is the re-probe interval while there is no network.
	OfflineRetry = 30 * time.Second
	// ProbeTimeout bounds the online probe.
	ProbeTimeout = 2 * time.Second
	// OnlineCache caches the probe result briefly per sweep.
	OnlineCache = 20 * time.Second
	// MinSleep floors the sleep.
	MinSleep = time.Second
)

// FailureBackoff widens with consecutive failures: 30s, 2m, 10m, then every
// half hour. Retrying is right, spinning is not.
var FailureBackoff = []time.Duration{
	30 * time.Second,
	2 * time.Minute,
	10 * time.Minute,
	30 * time.Minute,
}

func Backoff(failures int) time.Duration {
	return FailureBackoff[max(0, min(failures-1, len(FailureBackoff)-1))]
}

// ClampSleep bounds a computed sleep to [MinSleep, MaxSleep].
func ClampSleep(d time.Duration) time.Duration {
	if d > MaxSleep {
		d = MaxSleep
	}
	if d < MinSleep {
		d = MinSleep
	}
	return d
}

// Failure is one entry in a FailureTracker.
type Failure struct {
	Count int
	Until time.Time
}

// FailureTracker tracks consecutive failures per id with a backoff ladder.
type FailureTracker struct {
	mu       sync.Mutex
	failures map[string]*Failure
}

func NewFailureTracker() *FailureTracker { return &FailureTracker{failures: map[string]*Failure{}} }

// Suppressed reports whether id is sitting out a backoff; expired entries are
// cleared on read.
func (t *FailureTracker) Suppressed(id string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.failures[id]
	if f == nil {
		return false
	}
	if now.Before(f.Until) {
		return true
	}
	delete(t.failures, id)
	return false
}

// NoteFailure widens id's backoff and returns how long it now waits.
func (t *FailureTracker) NoteFailure(id string, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.failures == nil {
		t.failures = map[string]*Failure{}
	}
	f := t.failures[id]
	if f == nil {
		f = &Failure{}
		t.failures[id] = f
	}
	f.Count++
	step := Backoff(f.Count)
	f.Until = now.Add(step)
	if len(t.failures) > 32 {
		for k, v := range t.failures {
			if now.After(v.Until) {
				delete(t.failures, k)
			}
		}
	}
	return step
}

// ClearFailure forgets id.
func (t *FailureTracker) ClearFailure(id string) {
	t.mu.Lock()
	delete(t.failures, id)
	t.mu.Unlock()
}

// Remaining reports the shortest remaining backoff across ids, zero as soon
// as any one is free to attempt.
func (t *FailureTracker) Remaining(ids []string, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	wait := time.Duration(-1)
	for _, id := range ids {
		remaining := time.Duration(0)
		if f := t.failures[id]; f != nil {
			remaining = f.Until.Sub(now)
			if remaining < 0 {
				remaining = 0
			}
		}
		if remaining == 0 {
			return 0
		}
		if wait < 0 || remaining < wait {
			wait = remaining
		}
	}
	if wait < 0 {
		return 0
	}
	return wait
}

// Online probes network connectivity, cached briefly.
type Online struct {
	mu     sync.Mutex
	at     time.Time
	ok     bool
	prober func() bool
}

func NewOnline() *Online { return &Online{prober: probe} }

func NewOnlineWithProber(p func() bool) *Online { return &Online{prober: p} }

func (o *Online) Check() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.at.IsZero() && time.Since(o.at) < OnlineCache {
		return o.ok
	}
	o.at = time.Now()
	o.ok = o.prober()
	return o.ok
}

func probe() bool {
	ctx, cancel := context.WithTimeout(context.Background(), ProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://ipwho.is/", nil)
	if err != nil {
		return false
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode < 500
}

// Poke is a non-blocking nudge channel: never blocks, never queues more than
// one nudge.
type Poke struct{ ch chan struct{} }

func NewPoke() *Poke { return &Poke{ch: make(chan struct{}, 1)} }

func (p *Poke) Poke() {
	select {
	case p.ch <- struct{}{}:
	default:
	}
}

func (p *Poke) Chan() <-chan struct{} { return p.ch }

// Sleep runs one iteration: sleep up to d, or return early on poke/stop.
func (p *Poke) Sleep(ctx context.Context, d time.Duration) {
	d = ClampSleep(d)
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-p.ch:
	case <-timer.C:
	}
}
