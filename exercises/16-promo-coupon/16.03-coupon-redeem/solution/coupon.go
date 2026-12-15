//go:build exercise

package couponredeem

import (
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"
)

var (
	ErrInvalidRequest  = errors.New("invalid redeem request")
	ErrRedeemConflict  = errors.New("order already redeemed with different parameters")
	ErrOrderReleased   = errors.New("order already closed and coupon released")
	ErrThresholdNotMet = errors.New("coupon threshold not met")

	// 下面四个都包着 ErrCouponUnavailable，调用方可以只判断这一个。
	ErrCouponUnavailable = errors.New("coupon unavailable")
	ErrCouponNotFound    = fmt.Errorf("%w: not found", ErrCouponUnavailable)
	ErrNotOwner          = fmt.Errorf("%w: not owned by user", ErrCouponUnavailable)
	ErrCouponUsed        = fmt.Errorf("%w: already used", ErrCouponUnavailable)
	ErrCouponExpired     = fmt.Errorf("%w: expired", ErrCouponUnavailable)
)

const (
	TypeAmount   = 1 // 满减券，减 Amount 分
	TypeDiscount = 2 // 折扣券，Amount=85 表示 85 折

	StatusUnused  = 1
	StatusUsed    = 2
	StatusExpired = 3
)

// Coupon 是用户手里的一张券，批次的金额规则一并放在这里。
type Coupon struct {
	ID             int64
	UserID         int64
	Type           int
	ThresholdCents int64
	Amount         int64
	ExpireAt       time.Time

	Status      int
	UsedOrderID int64
	UsedAt      time.Time
}

type RedeemRequest struct {
	OrderID            int64
	UserID             int64
	CouponID           int64
	SubtotalCents      int64 // 原价合计
	PromoDiscountCents int64 // 满减已经减掉的金额
}

type Redemption struct {
	CouponDiscountCents int64
	FinalCents          int64
}

// OrderRecord 记住一笔订单用券的参数和结果，用来识别重试。
type OrderRecord struct {
	Request  RedeemRequest
	Result   Redemption
	Released bool
}

type Snapshot struct {
	Coupons map[int64]Coupon
	Orders  map[int64]OrderRecord
}

type Store struct {
	mu      sync.Mutex
	coupons map[int64]Coupon
	orders  map[int64]OrderRecord
}

func NewStore(coupons ...Coupon) *Store {
	s := &Store{coupons: make(map[int64]Coupon), orders: make(map[int64]OrderRecord)}
	for _, coupon := range coupons {
		s.coupons[coupon.ID] = coupon
	}
	return s
}

// ComputeDiscount 返回券在 base（满减之后的金额）上能减多少分，没达到门槛时返回 0。
func ComputeDiscount(coupon Coupon, base int64) int64 {
	if base <= 0 || base < coupon.ThresholdCents {
		return 0
	}
	switch coupon.Type {
	case TypeAmount:
		return max(0, min(coupon.Amount, base))
	case TypeDiscount:
		if coupon.Amount <= 0 || coupon.Amount >= 100 {
			return 0
		}
		off := 100 - coupon.Amount
		// 等于 base*off/100 向下取整，拆开算避免乘法溢出。
		return base/100*off + base%100*off/100
	default:
		return 0
	}
}

// Redeem 在满减后的金额上核销一张券。同一订单用相同参数重试时返回第一次的结果。
func (s *Store) Redeem(req RedeemRequest, now time.Time) (Redemption, error) {
	if req.OrderID <= 0 || req.UserID <= 0 || req.CouponID <= 0 || req.SubtotalCents <= 0 ||
		req.PromoDiscountCents < 0 || req.PromoDiscountCents > req.SubtotalCents {
		return Redemption{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if record, ok := s.orders[req.OrderID]; ok {
		if record.Request != req {
			return Redemption{}, ErrRedeemConflict
		}
		if record.Released {
			return Redemption{}, ErrOrderReleased
		}
		return record.Result, nil
	}

	coupon, ok := s.coupons[req.CouponID]
	if !ok {
		return Redemption{}, ErrCouponNotFound
	}
	if err := checkUsable(coupon, req.UserID, now); err != nil {
		return Redemption{}, err
	}

	base := req.SubtotalCents - req.PromoDiscountCents
	discount := ComputeDiscount(coupon, base)
	if discount <= 0 {
		return Redemption{}, ErrThresholdNotMet
	}

	coupon.Status = StatusUsed
	coupon.UsedOrderID = req.OrderID
	coupon.UsedAt = now
	s.coupons[coupon.ID] = coupon
	result := Redemption{discount, base - discount}
	s.orders[req.OrderID] = OrderRecord{Request: req, Result: result}
	return result, nil
}

func checkUsable(coupon Coupon, userID int64, now time.Time) error {
	switch {
	case coupon.UserID != userID:
		return ErrNotOwner
	case coupon.Status == StatusUsed:
		return ErrCouponUsed
	case coupon.Status != StatusUnused || !coupon.ExpireAt.After(now):
		return ErrCouponExpired
	}
	return nil
}

// Release 在关单或退款时退券，返回这次调用有没有真的退。
func (s *Store) Release(couponID, orderID int64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	coupon, ok := s.coupons[couponID]
	if !ok || coupon.Status != StatusUsed ||
		coupon.UsedOrderID != orderID {
		return false
	}

	coupon.Status = StatusExpired
	if coupon.ExpireAt.After(now) {
		coupon.Status = StatusUnused
	}
	coupon.UsedOrderID = 0
	coupon.UsedAt = time.Time{}
	s.coupons[couponID] = coupon

	record := s.orders[orderID]
	record.Released = true
	s.orders[orderID] = record
	return true
}

func (s *Store) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{Coupons: maps.Clone(s.coupons), Orders: maps.Clone(s.orders)}
}
