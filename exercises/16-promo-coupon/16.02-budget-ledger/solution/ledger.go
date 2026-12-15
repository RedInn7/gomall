//go:build exercise

package budgetledger

import (
	"errors"
	"maps"
	"math"
	"sync"
	"time"
)

var (
	ErrInvalidAmount   = errors.New("invalid amount")
	ErrInvalidOrder    = errors.New("invalid order id")
	ErrBudgetExhausted = errors.New("promo daily budget exhausted")
	ErrAmountOverflow  = errors.New("amount overflow")
)

// Rule 是账本里的一行 promo_rule。
type Rule struct {
	ID               int64
	DailyBudgetCents int64 // 0 表示不限
	ConsumedToday    int64 // BudgetDate 那一天已经用掉的预算
	BudgetDate       string
	Active           bool
	StartAt          time.Time
	EndAt            time.Time
}

// Candidate 是 16.01 算好的候选，已经按减免从大到小排好。
type Candidate struct {
	RuleID        int64
	DiscountCents int64
}

// Applied 是订单最终拿到的满减；RuleID 为 0 表示按原价下单。
type Applied struct {
	RuleID        int64
	DiscountCents int64
	BudgetDate    string
}

// ReleaseEvent 是关单事件，自带要退哪条规则、退多少、退到哪一天。
type ReleaseEvent struct {
	OrderID       int64
	RuleID        int64
	DiscountCents int64
	BudgetDate    string
}

// ReleaseRecord 是一行 promo_release 台账。
type ReleaseRecord struct {
	RuleID        int64
	DiscountCents int64
	Restored      bool // false 表示预算日已过，这笔额度作废
}

type Snapshot struct {
	Rules    map[int64]Rule
	Releases map[int64]ReleaseRecord // 按订单 ID
}

type Ledger struct {
	mu       sync.Mutex
	loc      *time.Location
	rules    map[int64]Rule
	releases map[int64]ReleaseRecord
}

func NewLedger(loc *time.Location, rules ...Rule) *Ledger {
	l := &Ledger{loc: loc, rules: make(map[int64]Rule), releases: make(map[int64]ReleaseRecord)}
	for _, rule := range rules {
		l.rules[rule.ID] = rule
	}
	return l
}

// BudgetDay 返回 t 在账本时区里的自然日。
func (l *Ledger) BudgetDay(t time.Time) string { return t.In(l.loc).Format(time.DateOnly) }

// Stop 停用一条规则。
func (l *Ledger) Stop(ruleID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if rule, ok := l.rules[ruleID]; ok {
		rule.Active = false
		l.rules[ruleID] = rule
	}
}

// Consume 对应真实代码里的一条条件 UPDATE：检查、按天重置、扣减一次完成。
func (l *Ledger) Consume(ruleID, amount int64, now time.Time) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	today := l.BudgetDay(now)

	l.mu.Lock()
	defer l.mu.Unlock()

	rule, ok := l.rules[ruleID]
	if !ok || !rule.Active || now.Before(rule.StartAt) || now.After(rule.EndAt) {
		return ErrBudgetExhausted
	}
	var used int64
	if rule.BudgetDate == today {
		used = rule.ConsumedToday
	}
	if rule.DailyBudgetCents > 0 && amount > rule.DailyBudgetCents-used {
		return ErrBudgetExhausted
	}
	if amount > math.MaxInt64-used {
		return ErrAmountOverflow
	}

	rule.ConsumedToday, rule.BudgetDate = used+amount, today
	l.rules[ruleID] = rule
	return nil
}

// ApplyBest 按顺序尝试候选，扣到第一条就停；全部扣不到时按原价下单。
func (l *Ledger) ApplyBest(candidates []Candidate, now time.Time) (Applied, error) {
	for _, c := range candidates {
		err := l.Consume(c.RuleID, c.DiscountCents, now)
		if err == nil {
			return Applied{c.RuleID, c.DiscountCents, l.BudgetDay(now)}, nil
		}
		if !errors.Is(err, ErrBudgetExhausted) {
			return Applied{}, err
		}
	}
	return Applied{}, nil
}

// Release 处理关单事件，返回这次调用有没有真的把预算加回去。
func (l *Ledger) Release(event ReleaseEvent) (bool, error) {
	if event.OrderID <= 0 {
		return false, ErrInvalidOrder
	}
	if event.RuleID == 0 || event.DiscountCents <= 0 {
		return false, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if _, done := l.releases[event.OrderID]; done {
		return false, nil
	}
	rule, ok := l.rules[event.RuleID]
	restored := ok &&
		rule.BudgetDate == event.BudgetDate &&
		rule.ConsumedToday >= event.DiscountCents
	if restored {
		rule.ConsumedToday -= event.DiscountCents
		l.rules[event.RuleID] = rule
	}
	l.releases[event.OrderID] = ReleaseRecord{event.RuleID, event.DiscountCents, restored}
	return restored, nil
}

func (l *Ledger) Snapshot() Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Snapshot{Rules: maps.Clone(l.rules), Releases: maps.Clone(l.releases)}
}
