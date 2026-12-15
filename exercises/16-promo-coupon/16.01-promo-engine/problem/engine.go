//go:build exercise

package promoengine

import (
	"errors"
)

var (
	ErrInvalidItem    = errors.New("invalid cart item")
	ErrAmountOverflow = errors.New("amount overflow")
)

const (
	RuleTypeAmount   = 1 // 满 X 减 Y
	RuleTypeDiscount = 2 // 满 X 打折

	ScopeAll      = 1 // 全场
	ScopeCategory = 2 // 类目
	ScopeProduct  = 3 // 商品

	// BpsBase 是折扣的分母，9000 表示 9 折。
	BpsBase = 10000
)

type CartItem struct {
	ProductID  int64
	CategoryID int64
	UnitCents  int64
	Quantity   int64
}

// Rule 是一条已生效、在活动时间内的满减规则。
type Rule struct {
	ID               int64
	RuleType         int
	Scope            int
	ScopeRefID       int64 // 类目 ID 或商品 ID，全场规则为 0
	ThresholdCents   int64
	DiscountCents    int64  // RuleTypeAmount 使用
	DiscountBps      int64  // RuleTypeDiscount 使用，折后比例
	DailyBudgetCents int64  // 0 表示不限
	ConsumedToday    int64  // BudgetDate 那一天已经用掉的预算
	BudgetDate       string // YYYY-MM-DD
}

type Candidate struct {
	RuleID        int64
	DiscountCents int64
}

// ApplicableSubtotal 返回规则作用范围内的商品合计，也就是 base。
func ApplicableSubtotal(items []CartItem, rule Rule) (int64, error) {
	// TODO 1：单价或数量 <= 0 时返回 0 和 ErrInvalidItem，不在作用范围内的商品也要检查。
	// TODO 2：按 Scope 挑出命中的商品：全场都算，类目比 CategoryID，商品比 ProductID。
	// TODO 3：累加 单价*数量；乘法或加法溢出时返回 0 和 ErrAmountOverflow。
	return 0, nil
}

// ComputeDiscount 返回规则在 base 上能减多少分，没达到门槛或配置非法时返回 0。
func ComputeDiscount(base int64, rule Rule) int64 {
	// TODO 4：base 没达到门槛返回 0；刚好等于门槛算达到。
	// TODO 5：满减取 DiscountCents，最多减到 base；DiscountCents <= 0 返回 0。
	// TODO 6：折扣只接受 0 < bps < BpsBase，减免向下取整，base 很大时不能溢出。
	return 0
}

// BudgetAllows 判断规则今天剩余的预算够不够减 discount。
func BudgetAllows(rule Rule, discount int64, today string) bool {
	// TODO 7：预算为 0 表示不限；BudgetDate 不是 today 时，已用额度按 0 算。
	// TODO 8：剩余额度刚好等于 discount 时够用。
	return false
}

// RankCandidates 返回全部可用规则，减免大的在前，减免相同时 ID 小的在前。
func RankCandidates(items []CartItem, rules []Rule, today string) ([]Candidate, error) {
	// TODO 9：先按全场口径检查购物车，有错误直接返回 nil 和该错误。
	// TODO 10：对每条规则算 base 和减免，留下减免大于 0 且预算够的。
	// TODO 11：按减免从大到小排，减免相同时 ID 小的在前；不要改动入参 rules。
	return nil, nil
}
