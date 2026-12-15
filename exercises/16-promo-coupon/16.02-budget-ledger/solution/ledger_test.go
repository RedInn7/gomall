//go:build exercise

package budgetledger

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"
)

var (
	beijing   = time.FixedZone("CST", 8*3600)
	noon      = time.Date(2026, 11, 11, 12, 0, 0, 0, beijing)
	today     = "2026-11-11"
	yesterday = "2026-11-10"
)

func rule(id, budget, consumed int64, date string) Rule {
	return Rule{
		ID: id, DailyBudgetCents: budget, ConsumedToday: consumed, BudgetDate: date, Active: true,
		StartAt: noon.AddDate(0, 0, -7), EndAt: noon.AddDate(0, 0, 7),
	}
}

const rounds = 200

func runTogether(n int, fn func(int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for index := 0; index < n; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(index)
		}()
	}
	close(start)
	wg.Wait()
}

func assertRule(t *testing.T, l *Ledger, id, consumed int64, date string) {
	t.Helper()
	got := l.Snapshot().Rules[id]
	if got.ConsumedToday != consumed || got.BudgetDate != date {
		t.Fatalf("rule %d = consumed %d on %q, want %d on %q", id, got.ConsumedToday, got.BudgetDate, consumed, date)
	}
}

func TestConsumeBoundaries(t *testing.T) {
	for _, test := range []struct {
		name     string
		rule     Rule
		amount   int64
		want     error
		consumed int64
		date     string
	}{
		{"first use", rule(1, 3000, 0, ""), 2000, nil, 2000, today},
		{"exactly uses up", rule(1, 3000, 1000, today), 2000, nil, 3000, today},
		{"one cent short", rule(1, 3000, 1001, today), 2000, ErrBudgetExhausted, 1001, today},
		{"unlimited", rule(1, 0, 900000, today), 2000, nil, 902000, today},
		{"new day restarts from zero", rule(1, 3000, 3000, yesterday), 2000, nil, 2000, today},
		{"new day failure leaves old row", rule(1, 3000, 2500, yesterday), 3001, ErrBudgetExhausted, 2500, yesterday},
		{"zero amount", rule(1, 3000, 1000, today), 0, ErrInvalidAmount, 1000, today},
		{"negative amount", rule(1, 3000, 1000, today), -1, ErrInvalidAmount, 1000, today},
		{"budget check does not overflow", rule(1, math.MaxInt64, 1000, today), math.MaxInt64, ErrBudgetExhausted, 1000, today},
		{"unlimited counter overflow", rule(1, 0, 1000, today), math.MaxInt64, ErrAmountOverflow, 1000, today},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := NewLedger(beijing, test.rule)
			if err := l.Consume(1, test.amount, noon); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			assertRule(t, l, 1, test.consumed, test.date)
		})
	}
}

func TestConsumeChecksRuleStateAndWindow(t *testing.T) {
	base := rule(1, 0, 0, "")
	for _, test := range []struct {
		name string
		now  time.Time
		want error
	}{
		{"at start", base.StartAt, nil},
		{"before start", base.StartAt.Add(-time.Nanosecond), ErrBudgetExhausted},
		{"at end", base.EndAt, nil},
		{"after end", base.EndAt.Add(time.Nanosecond), ErrBudgetExhausted},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := NewLedger(beijing, base).Consume(1, 100, test.now); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}

	l := NewLedger(beijing, base)
	l.Stop(1)
	if err := l.Consume(1, 100, noon); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("stopped rule: %v", err)
	}
	if err := l.Consume(99, 100, noon); !errors.Is(err, ErrBudgetExhausted) {
		t.Fatalf("unknown rule: %v", err)
	}
	if got := len(l.Snapshot().Rules); got != 1 {
		t.Fatalf("unknown rule was created, rules = %d", got)
	}
}

func TestConsumeUsesLedgerTimeZone(t *testing.T) {
	// UTC 11 月 10 日 17:30 是北京时间 11 月 11 日 01:30。
	utc := time.Date(2026, 11, 10, 17, 30, 0, 0, time.UTC)
	l := NewLedger(beijing, rule(1, 3000, 3000, yesterday))
	got, err := l.ApplyBest([]Candidate{{1, 2000}}, utc)
	if err != nil || got != (Applied{1, 2000, today}) {
		t.Fatalf("applied = %+v, %v", got, err)
	}
	assertRule(t, l, 1, 2000, today)
}

func TestApplyBestFallsBackInOrder(t *testing.T) {
	candidates := []Candidate{{1, 3000}, {2, 2000}, {3, 1000}}
	l := NewLedger(beijing, rule(1, 3000, 1, today), rule(2, 2000, 0, today), rule(3, 1000, 0, today))
	for index, want := range []Applied{{2, 2000, today}, {3, 1000, today}, {}} {
		got, err := l.ApplyBest(candidates, noon)
		if err != nil || got != want {
			t.Fatalf("order %d = %+v, %v, want %+v", index+1, got, err, want)
		}
	}
	assertRule(t, l, 1, 1, today)
	assertRule(t, l, 2, 2000, today)
	assertRule(t, l, 3, 1000, today)
	if got, err := l.ApplyBest(nil, noon); err != nil || got != (Applied{}) {
		t.Fatalf("no candidates = %+v, %v", got, err)
	}
}

func TestApplyBestStopsOnOtherErrors(t *testing.T) {
	l := NewLedger(beijing, rule(1, 100, 100, today), rule(2, 0, 0, today), rule(3, 0, 0, today))
	got, err := l.ApplyBest([]Candidate{{1, 3000}, {2, 0}, {3, 1000}}, noon)
	if !errors.Is(err, ErrInvalidAmount) || got != (Applied{}) {
		t.Fatalf("applied = %+v, %v, want zero value and ErrInvalidAmount", got, err)
	}
	assertRule(t, l, 3, 0, today)
}

func TestReleaseIsIdempotentByOrder(t *testing.T) {
	l := NewLedger(beijing, rule(1, 6000, 4000, today))
	event := ReleaseEvent{OrderID: 1001, RuleID: 1, DiscountCents: 2000, BudgetDate: today}
	for index, want := range []bool{true, false, false} {
		got, err := l.Release(event)
		if err != nil || got != want {
			t.Fatalf("delivery %d = %v, %v, want %v", index+1, got, err, want)
		}
	}
	assertRule(t, l, 1, 2000, today)
	if got := l.Snapshot().Releases[1001]; got != (ReleaseRecord{1, 2000, true}) {
		t.Fatalf("record = %+v", got)
	}
}

func TestReleaseOnlyRestoresSameBudgetDay(t *testing.T) {
	old := ReleaseEvent{OrderID: 1001, RuleID: 1, DiscountCents: 2000, BudgetDate: yesterday}

	// 今天已经有人扣过预算，昨天的额度作废，只记台账。
	l := NewLedger(beijing, rule(1, 6000, 4000, today))
	if got, err := l.Release(old); err != nil || got {
		t.Fatalf("cross-day release = %v, %v, want false", got, err)
	}
	assertRule(t, l, 1, 4000, today)
	if got, ok := l.Snapshot().Releases[1001]; !ok || got.Restored {
		t.Fatalf("record = %+v, exists %v, want an unrestored record", got, ok)
	}

	// 过了 0 点但今天还没人下单，规则行仍停在昨天，照常退。
	l = NewLedger(beijing, rule(1, 6000, 4000, yesterday))
	if got, err := l.Release(old); err != nil || !got {
		t.Fatalf("same budget day release = %v, %v, want true", got, err)
	}
	assertRule(t, l, 1, 2000, yesterday)
}

func TestReleaseEdgeCases(t *testing.T) {
	l := NewLedger(beijing, rule(1, 6000, 1999, today))
	if _, err := l.Release(ReleaseEvent{RuleID: 1, DiscountCents: 1, BudgetDate: today}); !errors.Is(err, ErrInvalidOrder) {
		t.Fatalf("missing order id: %v", err)
	}
	for _, event := range []ReleaseEvent{{OrderID: 1, BudgetDate: today}, {OrderID: 2, RuleID: 1, BudgetDate: today}} {
		if got, err := l.Release(event); err != nil || got {
			t.Fatalf("order without promo = %v, %v", got, err)
		}
	}
	if got := l.Snapshot().Releases; len(got) != 0 {
		t.Fatalf("records without promo = %+v", got)
	}
	// 计数不够减，以及规则不存在：都只记台账。
	for _, event := range []ReleaseEvent{{3, 1, 2000, today}, {4, 99, 2000, today}} {
		if got, err := l.Release(event); err != nil || got {
			t.Fatalf("release %+v = %v, %v", event, got, err)
		}
	}
	assertRule(t, l, 1, 1999, today)
	if got := l.Snapshot(); len(got.Releases) != 2 || len(got.Rules) != 1 {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestReleaseWorksAfterRuleStopped(t *testing.T) {
	l := NewLedger(beijing, rule(1, 6000, 2000, today))
	l.Stop(1)
	if got, err := l.Release(ReleaseEvent{1001, 1, 2000, today}); err != nil || !got {
		t.Fatalf("release = %v, %v, want true", got, err)
	}
	assertRule(t, l, 1, 0, today)
}

func TestConcurrentOrdersNeverOverspend(t *testing.T) {
	// 竞争窗口很窄，多跑几轮才稳定碰得到。
	for range rounds {
		// 昨天已花光，0 点一过 64 单同时到：最优只够 10 单，次优只够 20 单。
		l := NewLedger(beijing, rule(1, 30500, 30500, yesterday), rule(2, 20000, 20000, yesterday))
		candidates := []Candidate{{1, 3000}, {2, 1000}}
		results := make([]Applied, 64)
		errs := make([]error, 64)
		runTogether(64, func(index int) { results[index], errs[index] = l.ApplyBest(candidates, noon) })

		count := map[int64]int{}
		for index, got := range results {
			if errs[index] != nil {
				t.Fatalf("order %d: %v", index, errs[index])
			}
			count[got.RuleID]++
		}
		if count[1] != 10 || count[2] != 20 || count[0] != 34 {
			t.Fatalf("orders by rule = %v, want 10 / 20 / 34 at full price", count)
		}
		assertRule(t, l, 1, 30000, today)
		assertRule(t, l, 2, 20000, today)
	}
}

func TestConcurrentReleaseRestoresOnce(t *testing.T) {
	// 竞争窗口很窄，多跑几轮才稳定碰得到。
	for range rounds {
		l := NewLedger(beijing, rule(1, 200000, 130000, today))
		restored := make([]bool, 64)
		runTogether(64, func(index int) {
			restored[index], _ = l.Release(ReleaseEvent{1001, 1, 2000, today})
		})
		wins := 0
		for _, ok := range restored {
			if ok {
				wins++
			}
		}
		if wins != 1 {
			t.Fatalf("restored %d times, want 1", wins)
		}
		assertRule(t, l, 1, 128000, today)
	}
}

func TestConcurrentApplyAndReleaseConserveBudget(t *testing.T) {
	// 竞争窗口很窄，多跑几轮才稳定碰得到。
	for range rounds {
		l := NewLedger(beijing, rule(1, 20000, 0, ""))
		results := make([]Applied, 64)
		runTogether(64, func(index int) {
			applied, err := l.ApplyBest([]Candidate{{1, 2000}}, noon)
			if err != nil {
				t.Errorf("order %d: %v", index, err)
			}
			results[index] = applied
			if index%2 == 0 {
				event := ReleaseEvent{int64(index + 1), applied.RuleID, applied.DiscountCents, applied.BudgetDate}
				if _, err := l.Release(event); err != nil {
					t.Errorf("release %d: %v", index, err)
				}
			}
		})
		var kept int64
		for index, applied := range results {
			if index%2 == 1 {
				kept += applied.DiscountCents
			}
		}
		if kept > 20000 {
			t.Fatalf("subsidy = %d, over the daily budget", kept)
		}
		assertRule(t, l, 1, kept, today)
	}
}

func TestSnapshotReturnsCopy(t *testing.T) {
	l := NewLedger(beijing, rule(1, 6000, 2000, today))
	if _, err := l.Release(ReleaseEvent{1001, 1, 500, today}); err != nil {
		t.Fatal(err)
	}
	want := l.Snapshot()
	leaked := l.Snapshot()
	leaked.Rules[1] = Rule{}
	delete(leaked.Releases, 1001)
	if got := l.Snapshot(); !reflect.DeepEqual(got, want) || len(got.Releases) != 1 {
		t.Fatalf("snapshot leaked mutable state: %+v", got)
	}
}
