package desk

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"code-review-agent/internal/llm"
)

func TestMeterCallBudget(t *testing.T) {
	var cancelled error
	m := &meter{
		callsLimit: 2,
		cancel:     func(err error) { cancelled = err },
		last:       map[uint64]int64{},
		save:       func(int64) error { return nil },
	}
	if m.observeCall() {
		t.Fatal("first call reached limit")
	}
	if !m.observeCall() {
		t.Fatal("second call did not reach limit")
	}
	if m.callsUsed != 2 {
		t.Fatalf("calls used %d", m.callsUsed)
	}
	if cancelled != nil {
		t.Fatalf("call counter must not cancel until caller commits, got %v", cancelled)
	}
	m.cancel(errBudget)
	if cancelled != errBudget {
		t.Fatalf("cancelled %v", cancelled)
	}
}

func TestIndependentBudgetLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, shutdown := context.WithCancel(context.Background())
		defer shutdown()
		open, stop := budgetContext(parent, 0)
		defer stop(nil)
		timed, cancel := budgetContext(parent, 1)
		defer cancel(nil)
		var saved int64
		m := meter{cancel: stop, last: map[uint64]int64{}, save: func(n int64) error { saved = n; return nil }}
		m.observe(llm.UsageUpdate{RequestID: 1, TotalTokens: 50})
		m.observe(llm.UsageUpdate{RequestID: 2, TotalTokens: 30, Final: true})
		m.observe(llm.UsageUpdate{RequestID: 1, TotalTokens: 70, Final: true})
		if saved != 100 {
			t.Fatalf("unlimited usage: %d", saved)
		}
		time.Sleep(25 * time.Hour)
		synctest.Wait()
		if context.Cause(timed) != errBudget || open.Err() != nil {
			t.Fatal("time budgets not independent", context.Cause(timed), context.Cause(open))
		}
		shutdown()
		if open.Err() != context.Canceled {
			t.Fatal("unlimited task ignored shutdown")
		}
	})
}
