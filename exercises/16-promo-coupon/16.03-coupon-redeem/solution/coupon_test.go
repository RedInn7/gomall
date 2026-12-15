//go:build exercise

package couponredeem

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"
)

var (
	noon     = time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	expireAt = noon.Add(24 * time.Hour)
)

// 满 80 元减 30 元，属于用户 11。
func sampleCoupon() Coupon {
	return Coupon{
		ID: 501, UserID: 11, Type: TypeAmount, ThresholdCents: 8000, Amount: 3000,
		ExpireAt: expireAt, Status: StatusUnused,
	}
}

// 原价 100 元，满减减 20 元，券的基数正好 80 元。
func sampleRequest(orderID int64) RedeemRequest {
	return RedeemRequest{OrderID: orderID, UserID: 11, CouponID: 501, SubtotalCents: 10000, PromoDiscountCents: 2000}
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

func mustRedeem(t *testing.T, s *Store, orderID int64) Redemption {
	t.Helper()
	got, err := s.Redeem(sampleRequest(orderID), noon)
	if err != nil {
		t.Fatalf("redeem order %d: %v", orderID, err)
	}
	return got
}

func TestComputeDiscountBoundaries(t *testing.T) {
	amount := func(threshold, value int64) Coupon {
		return Coupon{Type: TypeAmount, ThresholdCents: threshold, Amount: value}
	}
	percent := func(value int64) Coupon { return Coupon{Type: TypeDiscount, Amount: value} }
	for _, test := range []struct {
		name   string
		coupon Coupon
		base   int64
		want   int64
	}{
		{"one cent below threshold", amount(5000, 1000), 4999, 0},
		{"exactly at threshold", amount(5000, 1000), 5000, 1000},
		{"capped at base", amount(0, 1000), 300, 300},
		{"negative amount is ignored", amount(0, -1), 300, 0},
		{"zero base", amount(0, 1000), 0, 0},
		{"85 percent floors", percent(85), 999, 149},
		{"percent zero", percent(0), 1000, 0},
		{"percent 100", percent(100), 1000, 0},
		{"unknown type", Coupon{Type: 9, Amount: 50}, 1000, 0},
		{"no overflow", percent(50), math.MaxInt64, math.MaxInt64 / 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ComputeDiscount(test.coupon, test.base); got != test.want {
				t.Fatalf("discount = %d, want %d", got, test.want)
			}
		})
	}
}

func TestRedeemAppliesAfterPromo(t *testing.T) {
	s := NewStore(sampleCoupon())
	if got := mustRedeem(t, s, 1001); got != (Redemption{CouponDiscountCents: 3000, FinalCents: 5000}) {
		t.Fatalf("redemption = %+v", got)
	}
	coupon := s.Snapshot().Coupons[501]
	if coupon.Status != StatusUsed || coupon.UsedOrderID != 1001 || !coupon.UsedAt.Equal(noon) {
		t.Fatalf("coupon = %+v", coupon)
	}
}

func TestThresholdUsesAmountAfterPromo(t *testing.T) {
	s := NewStore(sampleCoupon())
	// 原价 100 元够 80 元门槛，满减 20.01 元后只剩 79.99 元，不够。
	req := sampleRequest(1001)
	req.PromoDiscountCents = 2001
	if _, err := s.Redeem(req, noon); !errors.Is(err, ErrThresholdNotMet) {
		t.Fatalf("error = %v, want ErrThresholdNotMet", err)
	}
	got := s.Snapshot()
	if got.Coupons[501] != sampleCoupon() || len(got.Orders) != 0 {
		t.Fatalf("failed redeem wrote state: %+v", got)
	}
	// 同一订单换成能过的金额再来，不应被上次失败挡住。
	mustRedeem(t, s, 1001)
}

func TestRedeemCanReachZeroButNotNegative(t *testing.T) {
	coupon := sampleCoupon()
	coupon.ThresholdCents, coupon.Amount = 0, 99999
	got, err := NewStore(coupon).Redeem(sampleRequest(1001), noon)
	if err != nil || got != (Redemption{CouponDiscountCents: 8000, FinalCents: 0}) {
		t.Fatalf("redemption = %+v, %v", got, err)
	}
	// 满减已经减到 0，券没有可减的金额，不核销。
	req := sampleRequest(1002)
	req.PromoDiscountCents = req.SubtotalCents
	if _, err := NewStore(coupon).Redeem(req, noon); !errors.Is(err, ErrThresholdNotMet) {
		t.Fatalf("zero base error = %v, want ErrThresholdNotMet", err)
	}
}

func TestUnavailableCouponErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*Coupon, *RedeemRequest)
		now    time.Time
		want   error
	}{
		{"not found", func(_ *Coupon, r *RedeemRequest) { r.CouponID = 999 }, noon, ErrCouponNotFound},
		{"other user", func(_ *Coupon, r *RedeemRequest) { r.UserID = 12 }, noon, ErrNotOwner},
		{"used by another order", func(c *Coupon, _ *RedeemRequest) { c.Status, c.UsedOrderID = StatusUsed, 7 }, noon, ErrCouponUsed},
		{"marked expired", func(c *Coupon, _ *RedeemRequest) { c.Status = StatusExpired }, noon, ErrCouponExpired},
		{"expires right now", func(*Coupon, *RedeemRequest) {}, expireAt, ErrCouponExpired},
		{"owner before status", func(c *Coupon, r *RedeemRequest) { c.Status, r.UserID = StatusUsed, 12 }, expireAt, ErrNotOwner},
		{"used before expired", func(c *Coupon, _ *RedeemRequest) { c.Status = StatusUsed }, expireAt, ErrCouponUsed},
		{"expired before threshold", func(_ *Coupon, r *RedeemRequest) { r.SubtotalCents = 2000 }, expireAt, ErrCouponExpired},
	} {
		t.Run(test.name, func(t *testing.T) {
			coupon, req := sampleCoupon(), sampleRequest(1001)
			test.change(&coupon, &req)
			s := NewStore(coupon)
			_, err := s.Redeem(req, test.now)
			if !errors.Is(err, test.want) || !errors.Is(err, ErrCouponUnavailable) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			got := s.Snapshot()
			if got.Coupons[501] != coupon || len(got.Orders) != 0 {
				t.Fatalf("failed redeem wrote state: %+v", got)
			}
		})
	}
	if _, err := NewStore(sampleCoupon()).Redeem(sampleRequest(1001), expireAt.Add(-time.Nanosecond)); err != nil {
		t.Fatalf("one nanosecond before expiry: %v", err)
	}
}

func TestInvalidRequests(t *testing.T) {
	for name, change := range map[string]func(*RedeemRequest){
		"order id":              func(r *RedeemRequest) { r.OrderID = 0 },
		"user id":               func(r *RedeemRequest) { r.UserID = 0 },
		"coupon id":             func(r *RedeemRequest) { r.CouponID = 0 },
		"subtotal":              func(r *RedeemRequest) { r.SubtotalCents, r.PromoDiscountCents = 0, 0 },
		"negative promo":        func(r *RedeemRequest) { r.PromoDiscountCents = -1 },
		"promo above subtotal":  func(r *RedeemRequest) { r.PromoDiscountCents = 10001 },
		"invalid before lookup": func(r *RedeemRequest) { r.CouponID, r.SubtotalCents = 999, -1 },
	} {
		t.Run(name, func(t *testing.T) {
			s := NewStore(sampleCoupon())
			req := sampleRequest(1001)
			change(&req)
			if _, err := s.Redeem(req, noon); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("error = %v, want ErrInvalidRequest", err)
			}
			if got := s.Snapshot(); got.Coupons[501] != sampleCoupon() || len(got.Orders) != 0 {
				t.Fatalf("invalid request wrote state: %+v", got)
			}
		})
	}
}

func TestRedeemRetryReturnsFirstResult(t *testing.T) {
	s := NewStore(sampleCoupon())
	first := mustRedeem(t, s, 1001)
	before := s.Snapshot()
	// 重试到达时券已经过期，仍然返回第一次的结果。
	again, err := s.Redeem(sampleRequest(1001), expireAt.Add(time.Hour))
	if err != nil || again != first {
		t.Fatalf("retry = %+v, %v, want %+v", again, err, first)
	}
	changed := sampleRequest(1001)
	changed.SubtotalCents = 20000
	if _, err := s.Redeem(changed, noon); !errors.Is(err, ErrRedeemConflict) {
		t.Fatalf("changed amount: %v, want ErrRedeemConflict", err)
	}
	if got := s.Snapshot(); !reflect.DeepEqual(got, before) {
		t.Fatalf("retry changed state: %+v", got)
	}
}

func TestReleaseReturnsCouponOnce(t *testing.T) {
	s := NewStore(sampleCoupon())
	mustRedeem(t, s, 1001)
	if s.Release(501, 1002, noon) {
		t.Fatal("another order released the coupon")
	}
	if s.Release(999, 1001, noon) {
		t.Fatal("unknown coupon was released")
	}
	if !s.Release(501, 1001, noon) || s.Release(501, 1001, noon) {
		t.Fatal("release must succeed exactly once")
	}
	got := s.Snapshot()
	if got.Coupons[501] != sampleCoupon() || !got.Orders[1001].Released || len(got.Orders) != 1 {
		t.Fatalf("after release: %+v", got)
	}
}

func TestReleaseAfterExpiryMarksExpired(t *testing.T) {
	for _, test := range []struct {
		name string
		now  time.Time
		want int
	}{
		{"just before", expireAt.Add(-time.Nanosecond), StatusUnused},
		{"at expiry", expireAt, StatusExpired},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := NewStore(sampleCoupon())
			mustRedeem(t, s, 1001)
			if !s.Release(501, 1001, test.now) {
				t.Fatal("release did nothing")
			}
			got := s.Snapshot().Coupons[501]
			if got.Status != test.want || got.UsedOrderID != 0 || !got.UsedAt.IsZero() {
				t.Fatalf("coupon = %+v, want status %d", got, test.want)
			}
		})
	}
}

func TestLateMessagesOfClosedOrderDoNotTouchNextOrder(t *testing.T) {
	s := NewStore(sampleCoupon())
	mustRedeem(t, s, 1001)
	s.Release(501, 1001, noon)

	// 订单 1001 已关单，迟到的核销重试不能把券再占住。
	if _, err := s.Redeem(sampleRequest(1001), noon); !errors.Is(err, ErrOrderReleased) {
		t.Fatalf("late redeem: %v, want ErrOrderReleased", err)
	}
	changed := sampleRequest(1001)
	changed.SubtotalCents = 20000
	if _, err := s.Redeem(changed, noon); !errors.Is(err, ErrRedeemConflict) {
		t.Fatalf("late redeem with other amount: %v, want ErrRedeemConflict", err)
	}

	// 券给订单 1002 用掉后，1001 重复的关单消息不能把它退回来。
	mustRedeem(t, s, 1002)
	if s.Release(501, 1001, noon) {
		t.Fatal("late release of order 1001 took the coupon from order 1002")
	}
	if got := s.Snapshot().Coupons[501]; got.Status != StatusUsed || got.UsedOrderID != 1002 {
		t.Fatalf("coupon = %+v, want used by 1002", got)
	}
}

func TestConcurrentOrdersUseCouponOnce(t *testing.T) {
	// 竞争窗口很窄，多跑几轮才稳定碰得到。
	for range rounds {
		s := NewStore(sampleCoupon())
		errs := make([]error, 64)
		runTogether(64, func(index int) { _, errs[index] = s.Redeem(sampleRequest(int64(index+1)), noon) })
		wins := 0
		for index, err := range errs {
			if err == nil {
				wins++
			} else if !errors.Is(err, ErrCouponUsed) {
				t.Fatalf("order %d: %v", index+1, err)
			}
		}
		if got := s.Snapshot(); wins != 1 || len(got.Orders) != 1 {
			t.Fatalf("coupon used %d times, orders %d, want 1 / 1", wins, len(got.Orders))
		}
	}
}

func TestConcurrentRetriesGetSameResult(t *testing.T) {
	// 竞争窗口很窄，多跑几轮才稳定碰得到。
	for range rounds {
		s := NewStore(sampleCoupon())
		results := make([]Redemption, 64)
		errs := make([]error, 64)
		runTogether(64, func(index int) { results[index], errs[index] = s.Redeem(sampleRequest(1001), noon) })
		for index := range results {
			if errs[index] != nil || results[index] != (Redemption{3000, 5000}) {
				t.Fatalf("retry %d = %+v, %v", index, results[index], errs[index])
			}
		}
	}
}

func TestConcurrentReleaseHappensOnce(t *testing.T) {
	// 竞争窗口很窄，多跑几轮才稳定碰得到。
	for range rounds {
		s := NewStore(sampleCoupon())
		mustRedeem(t, s, 1001)
		released := make([]bool, 64)
		runTogether(64, func(index int) { released[index] = s.Release(501, 1001, noon) })
		wins := 0
		for _, ok := range released {
			if ok {
				wins++
			}
		}
		if wins != 1 {
			t.Fatalf("released %d times, want 1", wins)
		}
	}
}

func TestSnapshotReturnsCopy(t *testing.T) {
	s := NewStore(sampleCoupon())
	mustRedeem(t, s, 1001)
	want := s.Snapshot()
	leaked := s.Snapshot()
	leaked.Coupons[501] = Coupon{}
	delete(leaked.Orders, 1001)
	if got := s.Snapshot(); !reflect.DeepEqual(got, want) || len(got.Orders) != 1 {
		t.Fatalf("snapshot leaked mutable state: %+v", got)
	}
}
