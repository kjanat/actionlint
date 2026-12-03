package network

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrLookupBudgetExhausted = errors.New("reference lookup exceeded its time budget")

type lookupBudget struct {
	mu          sync.Mutex
	timer       *time.Timer
	remaining   time.Duration
	resumed     time.Time
	waiting     int
	activeForks int
	generation  uint64
	stopped     bool
	cancel      context.CancelCauseFunc
}

type lookupBudgetKey struct{}

func StartLookupBudget(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(parent)
	budget := &lookupBudget{remaining: limit, cancel: cancel}
	budget.mu.Lock()
	budget.arm()
	budget.mu.Unlock()
	context.AfterFunc(ctx, func() { budget.stop(context.Cause(ctx)) })
	return context.WithValue(ctx, lookupBudgetKey{}, budget), func() {
		budget.stop(context.Canceled)
	}
}

func (b *lookupBudget) stop(cause error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return
	}
	b.stopped = true
	b.timer.Stop()
	b.cancel(cause)
}

// arm starts a timer for the remaining lookup time. The caller must hold mu.
func (b *lookupBudget) arm() {
	b.resumed = time.Now()
	b.generation++
	generation := b.generation
	b.timer = time.AfterFunc(max(b.remaining, 0), func() { b.expire(generation) })
}

func (b *lookupBudget) expire(generation uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped || b.paused() || generation != b.generation {
		return
	}
	b.stopped = true
	b.cancel(ErrLookupBudgetExhausted)
}

func WaitOutsideLookupBudget(ctx context.Context, wait func() error) error {
	budget, _ := ctx.Value(lookupBudgetKey{}).(*lookupBudget)
	if budget == nil {
		return wait()
	}
	if fork, _ := ctx.Value(lookupBudgetForkKey{}).(*lookupBudgetFork); fork != nil && fork.budget == budget {
		fork.updateWaits(1)
		defer fork.updateWaits(-1)
	} else {
		budget.pause()
		defer budget.resume()
	}
	return wait()
}

type lookupBudgetForkKey struct{}

type lookupBudgetFork struct {
	budget *lookupBudget
	waits  int
}

// ForkLookupBudget tracks a concurrent operation independently of its parent.
// The operation must call finish when it returns. A parent waiting for its
// forks should wait outside the budget, so their active time controls the timer.
func ForkLookupBudget(ctx context.Context) (context.Context, func()) {
	budget, _ := ctx.Value(lookupBudgetKey{}).(*lookupBudget)
	if budget == nil {
		return ctx, func() {}
	}
	fork := &lookupBudgetFork{budget: budget}
	budget.updateActiveForks(1)
	return context.WithValue(ctx, lookupBudgetForkKey{}, fork), func() { budget.updateActiveForks(-1) }
}

func (b *lookupBudget) updateActiveForks(delta int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	wasPaused := b.paused()
	b.activeForks += delta
	b.updateTimer(wasPaused)
}

func (f *lookupBudgetFork) updateWaits(delta int) {
	b := f.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	wasPaused := b.paused()
	if f.waits == 0 {
		b.activeForks--
	}
	f.waits += delta
	if f.waits == 0 {
		b.activeForks++
	}
	b.updateTimer(wasPaused)
}

// paused and updateTimer require the caller to hold mu.
func (b *lookupBudget) paused() bool {
	return b.waiting != 0 && b.activeForks == 0
}

func (b *lookupBudget) updateTimer(wasPaused bool) {
	if b.stopped || b.paused() == wasPaused {
		return
	}
	if wasPaused {
		b.arm()
		return
	}
	b.timer.Stop()
	b.generation++
	b.remaining -= time.Since(b.resumed)
	if b.remaining <= 0 {
		b.stopped = true
		b.cancel(ErrLookupBudgetExhausted)
	}
}

func (b *lookupBudget) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	wasPaused := b.paused()
	b.waiting++
	b.updateTimer(wasPaused)
}

func (b *lookupBudget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	wasPaused := b.paused()
	b.waiting--
	b.updateTimer(wasPaused)
}
