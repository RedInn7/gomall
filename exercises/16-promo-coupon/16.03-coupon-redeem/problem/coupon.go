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
	// TODO 1：base 没达到门槛返回 0；刚好等于门槛算达到。
	// TODO 2：满减券取 Amount，最多减到 base；Amount <= 0 返回 0。
	// TODO 3：折扣券只接受 0 < Amount < 100，减免向下取整，base 很大时不能溢出。
	return 0
}

// Redeem 在满减后的金额上核销一张券。同一订单用相同参数重试时返回第一次的结果。
func (s *Store) Redeem(req RedeemRequest, now time.Time) (Redemption, error) {
	// TODO 4：校验请求，非法返回 ErrInvalidRequest。
	// TODO 5：锁住“查订单记录、查券、算减免、写回”整个过程。
	// TODO 6：订单已有记录：参数不同返回 ErrRedeemConflict，已退券返回 ErrOrderReleased，
	//         否则返回第一次的结果。
	// TODO 7：依次检查券是否存在、是否本人、是否已使用、是否已过期。
	// TODO 8：用满减后的金额算减免，减免为 0 返回 ErrThresholdNotMet。
	// TODO 9：全部通过后再改券的状态、写订单记录。
	return Redemption{}, nil
}

// Release 在关单或退款时退券，返回这次调用有没有真的退。
func (s *Store) Release(couponID, orderID int64, now time.Time) bool {
	// TODO 10：只有“已使用，并且正是被 orderID 用掉”的券才能退，否则返回 false。
	// TODO 11：还没过期回到 StatusUnused，已过期改成 StatusExpired，清空 UsedOrderID 和 UsedAt。
	// TODO 12：把订单记录标成 Released，返回 true。
	return false
}

func (s *Store) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{Coupons: maps.Clone(s.coupons), Orders: maps.Clone(s.orders)}
}
