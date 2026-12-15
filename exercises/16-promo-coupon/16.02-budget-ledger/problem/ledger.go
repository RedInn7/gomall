//go:build exercise

package budgetledger

import (
	"errors"
	"maps"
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
	// TODO 1：amount <= 0 返回 ErrInvalidAmount。
	// TODO 2：锁住“读规则行、检查、写回”整个过程。
	// TODO 3：规则不存在、已停用、不在 [StartAt, EndAt] 内，返回 ErrBudgetExhausted。
	// TODO 4：BudgetDate 不是今天时已用额度按 0 算；剩余不够返回 ErrBudgetExhausted。
	// TODO 5：累加会溢出时返回 ErrAmountOverflow。
	// TODO 6：全部通过后再写 ConsumedToday 和 BudgetDate，失败时规则行保持原样。
	return nil
}

// ApplyBest 按顺序尝试候选，扣到第一条就停；全部扣不到时按原价下单。
func (l *Ledger) ApplyBest(candidates []Candidate, now time.Time) (Applied, error) {
	// TODO 7：按顺序调用 Consume，第一条成功的就是结果。
	// TODO 8：只有 ErrBudgetExhausted 才试下一条，其他错误立刻返回。
	// TODO 9：全部扣不到时返回零值 Applied 和 nil。
	return Applied{}, nil
}

// Release 处理关单事件，返回这次调用有没有真的把预算加回去。
func (l *Ledger) Release(event ReleaseEvent) (bool, error) {
	// TODO 10：OrderID <= 0 返回 ErrInvalidOrder；没命中满减的订单直接返回 false，不写台账。
	// TODO 11：订单已有台账时返回 false，什么都不改。
	// TODO 12：BudgetDate 相同且 ConsumedToday 够减时才加回预算，不看规则是否停用。
	// TODO 13：不管有没有加回，都写一行台账，Restored 如实记录。
	return false, nil
}

func (l *Ledger) Snapshot() Snapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Snapshot{Rules: maps.Clone(l.rules), Releases: maps.Clone(l.releases)}
}
