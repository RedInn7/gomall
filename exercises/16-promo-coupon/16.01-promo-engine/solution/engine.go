//go:build exercise

package promoengine

import (
	"cmp"
	"errors"
	"math"
	"slices"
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
	for _, item := range items {
		if item.UnitCents <= 0 || item.Quantity <= 0 {
			return 0, ErrInvalidItem
		}
	}

	var sum int64
	for _, item := range items {
		if !inScope(item, rule) {
			continue
		}
		if item.UnitCents > math.MaxInt64/item.Quantity {
			return 0, ErrAmountOverflow
		}
		line := item.UnitCents * item.Quantity
		if sum > math.MaxInt64-line {
			return 0, ErrAmountOverflow
		}
		sum += line
	}
	return sum, nil
}

func inScope(item CartItem, rule Rule) bool {
	switch rule.Scope {
	case ScopeAll:
		return true
	case ScopeCategory:
		return item.CategoryID == rule.ScopeRefID
	case ScopeProduct:
		return item.ProductID == rule.ScopeRefID
	default:
		return false
	}
}

// ComputeDiscount 返回规则在 base 上能减多少分，没达到门槛或配置非法时返回 0。
func ComputeDiscount(base int64, rule Rule) int64 {
	if base <= 0 || base < rule.ThresholdCents {
		return 0
	}
	switch rule.RuleType {
	case RuleTypeAmount:
		return max(0, min(rule.DiscountCents, base))
	case RuleTypeDiscount:
		if rule.DiscountBps <= 0 || rule.DiscountBps >= BpsBase {
			return 0
		}
		off := BpsBase - rule.DiscountBps
		// 等于 base*off/BpsBase 向下取整，拆开算避免乘法溢出。
		return base/BpsBase*off +
			base%BpsBase*off/BpsBase
	default:
		return 0
	}
}

// BudgetAllows 判断规则今天剩余的预算够不够减 discount。
func BudgetAllows(rule Rule, discount int64, today string) bool {
	if rule.DailyBudgetCents == 0 {
		return true
	}
	var used int64
	if rule.BudgetDate == today {
		used = rule.ConsumedToday
	}
	return discount <= rule.DailyBudgetCents-used
}

// RankCandidates 返回全部可用规则，减免大的在前，减免相同时 ID 小的在前。
func RankCandidates(items []CartItem, rules []Rule, today string) ([]Candidate, error) {
	// 先按全场口径算一遍：购物车本身有问题时，不管有没有规则都报错。
	if _, err := ApplicableSubtotal(items, Rule{Scope: ScopeAll}); err != nil {
		return nil, err
	}

	var out []Candidate
	for _, rule := range rules {
		base, err := ApplicableSubtotal(items, rule)
		if err != nil {
			return nil, err
		}
		discount := ComputeDiscount(base, rule)
		if discount <= 0 || !BudgetAllows(rule, discount, today) {
			continue
		}
		out = append(out, Candidate{rule.ID, discount})
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return cmp.Or(
			cmp.Compare(b.DiscountCents, a.DiscountCents),
			cmp.Compare(a.RuleID, b.RuleID),
		)
	})
	return out, nil
}
