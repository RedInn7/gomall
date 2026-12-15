//go:build exercise

package orphanrepair

import (
	"errors"
	"strings"
)

const (
	ClaimOrphanGrace int64 = 60   // 抢到不足 60 秒的名单项算在途，不能当孤儿
	RefundHold       int64 = 3600 // 过期后还有名单项没补上时，退款最多等 3600 秒
)

var (
	ErrAlreadyTaken   = errors.New("已领取过本红包")
	ErrDrained        = errors.New("红包已抢完")
	ErrDuplicateClaim = errors.New("领取记录已存在")
	ErrEnded          = errors.New("红包已结束")
	ErrClaimRepairing = errors.New("红包领取正由对账补领")
	ErrNotExpired     = errors.New("红包还没过期")
	ErrRefundHeld     = errors.New("还有名单项没补上，本轮先不退款")
)

// Rollback 对应回补 Lua。
func (c *Cache) Rollback(userID uint, amount int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, ok := c.claimed[userID]
	if !ok {
		return nil // 已经回补过
	}
	if strings.HasSuffix(raw, ":r") {
		return ErrClaimRepairing // 对账已接手，绝不放回
	}
	c.amounts = append([]int64{amount}, c.amounts...)
	delete(c.claimed, userID)
	return nil
}

// LockForRepair 对应补领抢占 Lua：名单项还是 raw 才能加上 :r。
func (c *Cache) LockForRepair(userID uint, raw string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, ok := c.claimed[userID]
	if !ok || cur != raw {
		return false // 被回补了，或者回补后又重新抢了一份
	}
	if !strings.HasSuffix(cur, ":r") {
		c.claimed[userID] = cur + ":r"
	}
	return true
}

// RefundLeft 对应退款事务：剩余金额只按数据库算。
func (d *Store) RefundLeft() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.status != StatusActive {
		return 0
	}
	left := d.total
	for _, amount := range d.claims {
		left -= amount
	}
	d.status = StatusRefunded
	d.escrow -= left
	d.refunded += left
	return left
}

type Service struct {
	Cache *Cache
	Store *Store
}

// ReconcileResult 是一轮对账的结果。
type ReconcileResult struct {
	Repaired int  // 本轮真正补发成功的份数
	Pending  bool // 还有在途、没抢占到或补发失败的名单项
}

// Reconcile 对账一轮：找出孤儿名单项并补发。
func (s *Service) Reconcile(now int64) ReconcileResult {
	var r ReconcileResult
	if s.Store.Status() != StatusActive {
		return r
	}
	marks := s.Cache.ListClaimed()
	inDB := s.Store.ListClaims()
	for uid, m := range marks {
		if _, ok := inDB[uid]; ok {
			continue
		}
		if now-m.At < ClaimOrphanGrace {
			r.Pending = true
			continue
		}
		if !s.Cache.LockForRepair(uid, m.Raw) {
			r.Pending = true // 分不清是原请求回补了，还是别的任务正在补，本轮不下结论
			continue
		}
		err := s.Store.ClaimTx(uid, m.Amount)
		if err == nil {
			r.Repaired++
			continue
		}
		if errors.Is(err, ErrEnded) {
			break // 已退款，剩下的都补不了
		}
		if _, ok := s.Store.GetClaim(uid); !ok {
			r.Pending = true // 没落库，:r 留着，下一轮接着补
		}
	}
	return r
}

// Compensate 慢请求的领取事务报错后走这里，txErr 是事务的错误。
func (s *Service) Compensate(userID uint, amount int64, txErr error) (int64, error) {
	if existing, ok := s.Store.GetClaim(userID); ok {
		return existing, nil
	}
	if errors.Is(txErr, ErrEnded) {
		return 0, txErr
	}
	if err := s.Cache.Rollback(userID, amount); errors.Is(err, ErrClaimRepairing) {
		// 对账接手了：再问一次数据库，补上了就按成功返回
		if existing, ok := s.Store.GetClaim(userID); ok {
			return existing, nil
		}
	}
	return 0, txErr
}

// Expire 过期回收：先补孤儿，再退剩余，返回本次退给发包人的金额。
func (s *Service) Expire(now int64) (int64, error) {
	if now < s.Store.ExpireAt() {
		return 0, ErrNotExpired
	}
	if s.Store.Status() != StatusActive {
		return 0, nil
	}
	r := s.Reconcile(now)
	overdue := now - s.Store.ExpireAt()
	if r.Pending && overdue < RefundHold {
		return 0, ErrRefundHeld
	}
	left := s.Store.RefundLeft()
	s.Cache.ReleaseLeft()
	return left, nil
}
