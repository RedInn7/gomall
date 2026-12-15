//go:build exercise

package promoengine

import (
	"errors"
	"math"
	"slices"
	"testing"
)

const today = "2026-11-11"

// 手机壳 30 元两件（类目 10），耳机 90 元一件（类目 20），合计 150 元。
func sampleCart() []CartItem {
	return []CartItem{
		{ProductID: 1, CategoryID: 10, UnitCents: 3000, Quantity: 2},
		{ProductID: 2, CategoryID: 20, UnitCents: 9000, Quantity: 1},
	}
}

func TestApplicableSubtotalByScope(t *testing.T) {
	for _, test := range []struct {
		name string
		rule Rule
		want int64
	}{
		{"all", Rule{Scope: ScopeAll}, 15000},
		{"category", Rule{Scope: ScopeCategory, ScopeRefID: 10}, 6000},
		{"product", Rule{Scope: ScopeProduct, ScopeRefID: 2}, 9000},
		{"category misses", Rule{Scope: ScopeCategory, ScopeRefID: 99}, 0},
		{"category id is not product id", Rule{Scope: ScopeCategory, ScopeRefID: 1}, 0},
		{"unknown scope", Rule{Scope: 9, ScopeRefID: 1}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ApplicableSubtotal(sampleCart(), test.rule)
			if err != nil || got != test.want {
				t.Fatalf("subtotal = %d, %v, want %d", got, err, test.want)
			}
		})
	}
}

func TestApplicableSubtotalRejectsBadItems(t *testing.T) {
	huge := CartItem{ProductID: 1, CategoryID: 10, UnitCents: math.MaxInt64, Quantity: 1}
	one := CartItem{ProductID: 2, CategoryID: 20, UnitCents: 1, Quantity: 1}
	all := Rule{Scope: ScopeAll}
	for _, test := range []struct {
		name  string
		items []CartItem
		rule  Rule
		want  error
	}{
		{"zero price", []CartItem{{ProductID: 1, UnitCents: 0, Quantity: 1}}, all, ErrInvalidItem},
		{"negative price", []CartItem{{ProductID: 1, UnitCents: -1, Quantity: 1}}, all, ErrInvalidItem},
		{"zero quantity", []CartItem{{ProductID: 1, UnitCents: 1, Quantity: 0}}, all, ErrInvalidItem},
		{"negative quantity", []CartItem{{ProductID: 1, UnitCents: 1, Quantity: -1}}, all, ErrInvalidItem},
		{"bad item out of scope", []CartItem{one, {ProductID: 3, UnitCents: 0, Quantity: 1}}, Rule{Scope: ScopeProduct, ScopeRefID: 2}, ErrInvalidItem},
		{"line overflow", []CartItem{{ProductID: 1, UnitCents: math.MaxInt64, Quantity: 2}}, all, ErrAmountOverflow},
		{"sum overflow", []CartItem{huge, one}, all, ErrAmountOverflow},
		{"invalid before overflow", []CartItem{huge, one, {ProductID: 3, UnitCents: 1, Quantity: 0}}, all, ErrInvalidItem},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ApplicableSubtotal(test.items, test.rule)
			if !errors.Is(err, test.want) || got != 0 {
				t.Fatalf("subtotal = %d, %v, want 0, %v", got, err, test.want)
			}
		})
	}
	if got, err := ApplicableSubtotal([]CartItem{huge}, all); err != nil || got != math.MaxInt64 {
		t.Fatalf("exact max = %d, %v", got, err)
	}
}

func TestComputeDiscountBoundaries(t *testing.T) {
	amount := func(threshold, discount int64) Rule {
		return Rule{RuleType: RuleTypeAmount, ThresholdCents: threshold, DiscountCents: discount}
	}
	bps := func(value int64) Rule { return Rule{RuleType: RuleTypeDiscount, DiscountBps: value} }
	for _, test := range []struct {
		name string
		base int64
		rule Rule
		want int64
	}{
		{"one cent below threshold", 19999, amount(20000, 2000), 0},
		{"exactly at threshold", 20000, amount(20000, 2000), 2000},
		{"capped at base", 500, amount(0, 2000), 500},
		{"negative amount is ignored", 500, amount(0, -1), 0},
		{"zero base", 0, amount(0, 2000), 0},
		{"90 percent floors", 9999, bps(9000), 999},
		{"rounds down to zero", 9, bps(9000), 0},
		{"lowest valid bps", 10000, bps(1), 9999},
		{"highest valid bps", 10000, bps(9999), 1},
		{"bps zero", 10000, bps(0), 0},
		{"bps negative", 10000, bps(-1), 0},
		{"bps equals base", 10000, bps(BpsBase), 0},
		{"bps above base", 10000, bps(BpsBase + 1), 0},
		{"unknown type", 10000, Rule{RuleType: 9, DiscountCents: 100, DiscountBps: 9000}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ComputeDiscount(test.base, test.rule); got != test.want {
				t.Fatalf("discount = %d, want %d", got, test.want)
			}
		})
	}
}

func TestDiscountDoesNotOverflow(t *testing.T) {
	rule := Rule{RuleType: RuleTypeDiscount, DiscountBps: 5000}
	if got, want := ComputeDiscount(math.MaxInt64, rule), int64(math.MaxInt64/2); got != want {
		t.Fatalf("discount = %d, want %d", got, want)
	}
}

func TestBudgetAllowsResetsByDay(t *testing.T) {
	for _, test := range []struct {
		name     string
		rule     Rule
		discount int64
		want     bool
	}{
		{"unlimited", Rule{ConsumedToday: 999999, BudgetDate: today}, 2000, true},
		{"exactly enough", Rule{DailyBudgetCents: 3000, ConsumedToday: 1000, BudgetDate: today}, 2000, true},
		{"one cent short", Rule{DailyBudgetCents: 3000, ConsumedToday: 1001, BudgetDate: today}, 2000, false},
		{"yesterday is spent", Rule{DailyBudgetCents: 3000, ConsumedToday: 3000, BudgetDate: "2026-11-10"}, 2000, true},
		{"never used", Rule{DailyBudgetCents: 3000}, 3000, true},
		{"larger than whole budget", Rule{DailyBudgetCents: 3000}, 3001, false},
		{"huge values", Rule{DailyBudgetCents: math.MaxInt64, ConsumedToday: math.MaxInt64 - 1, BudgetDate: today}, 2, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := BudgetAllows(test.rule, test.discount, today); got != test.want {
				t.Fatalf("allowed = %v, want %v", got, test.want)
			}
		})
	}
}

func TestRankUsesScopedBaseForThresholdAndDiscount(t *testing.T) {
	rules := []Rule{
		// 类目 10 只有 60 元，整单 150 元也不能替它凑门槛。
		{ID: 1, RuleType: RuleTypeAmount, Scope: ScopeCategory, ScopeRefID: 10, ThresholdCents: 10000, DiscountCents: 5000},
		// 商品 2 打 9 折：减 9 元，不是整单的 15 元。
		{ID: 2, RuleType: RuleTypeDiscount, Scope: ScopeProduct, ScopeRefID: 2, ThresholdCents: 9000, DiscountBps: 9000},
		// 一件商品都没命中，门槛为 0 也不能成为候选。
		{ID: 3, RuleType: RuleTypeAmount, Scope: ScopeCategory, ScopeRefID: 99, DiscountCents: 100},
	}
	got, err := RankCandidates(sampleCart(), rules, today)
	if err != nil || !slices.Equal(got, []Candidate{{RuleID: 2, DiscountCents: 900}}) {
		t.Fatalf("candidates = %+v, %v", got, err)
	}
}

func TestRankReturnsEveryCandidateInOrder(t *testing.T) {
	rules := []Rule{
		{ID: 7, RuleType: RuleTypeAmount, Scope: ScopeAll, ThresholdCents: 10000, DiscountCents: 1000},
		{ID: 5, RuleType: RuleTypeAmount, Scope: ScopeAll, ThresholdCents: 15000, DiscountCents: 2000, DailyBudgetCents: 3000, ConsumedToday: 3000, BudgetDate: "2026-11-10"},
		{ID: 9, RuleType: RuleTypeAmount, Scope: ScopeAll, ThresholdCents: 10000, DiscountCents: 3000, DailyBudgetCents: 5000, ConsumedToday: 2001, BudgetDate: today},
		{ID: 3, RuleType: RuleTypeAmount, Scope: ScopeAll, ThresholdCents: 10000, DiscountCents: 1000},
		{ID: 4, RuleType: RuleTypeDiscount, Scope: ScopeAll, DiscountBps: 9000},
	}
	before := slices.Clone(rules)
	got, err := RankCandidates(sampleCart(), rules, today)
	want := []Candidate{{5, 2000}, {4, 1500}, {3, 1000}, {7, 1000}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("candidates = %+v, %v, want %+v", got, err, want)
	}
	if !slices.Equal(rules, before) {
		t.Fatalf("input rules were modified: %+v", rules)
	}
}

func TestRankRejectsBadCartEvenWithoutRules(t *testing.T) {
	bad := []CartItem{{ProductID: 1, UnitCents: 100, Quantity: 0}}
	if got, err := RankCandidates(bad, nil, today); !errors.Is(err, ErrInvalidItem) || got != nil {
		t.Fatalf("candidates = %+v, %v, want nil, ErrInvalidItem", got, err)
	}
	// 规则只命中商品 2，但整车合计已经溢出，这张单算不出应付金额。
	overflow := []CartItem{
		{ProductID: 1, UnitCents: math.MaxInt64, Quantity: 1},
		{ProductID: 2, UnitCents: 10000, Quantity: 1},
	}
	rules := []Rule{{ID: 1, RuleType: RuleTypeAmount, Scope: ScopeProduct, ScopeRefID: 2, DiscountCents: 100}}
	if got, err := RankCandidates(overflow, rules, today); !errors.Is(err, ErrAmountOverflow) || got != nil {
		t.Fatalf("candidates = %+v, %v, want nil, ErrAmountOverflow", got, err)
	}
	if got, err := RankCandidates(nil, rules, today); err != nil || len(got) != 0 {
		t.Fatalf("empty cart = %+v, %v", got, err)
	}
}
