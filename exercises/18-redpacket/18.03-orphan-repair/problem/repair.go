//go:build exercise

package orphanrepair

import "errors"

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
	// TODO 1：在 c.mu 的同一次加锁里完成。名单上没有这个人：已回补过，返回 nil，什么都不放。
	// TODO 2：名单项以 ":r" 结尾：对账已接手，返回 ErrClaimRepairing，什么都不改。
	// TODO 3：否则把 amount 放回 amounts 头部，删除名单项，返回 nil。
	return nil
}

// LockForRepair 对应补领抢占 Lua：名单项还是 raw 才能加上 :r。
func (c *Cache) LockForRepair(userID uint, raw string) bool {
	// TODO 4：在 c.mu 的同一次加锁里完成。当前名单项不存在或不等于 raw，返回 false。
	// TODO 5：相等就加上 ":r" 并返回 true；已经带 ":r" 的不再重复加，同样返回 true。
	return false
}

// RefundLeft 对应退款事务：剩余金额只按数据库算。
func (d *Store) RefundLeft() int64 {
	// TODO 6：在 d.mu 的同一次加锁里完成。status 不是 active 时返回 0，什么都不改。
	// TODO 7：left = total - 所有 claims 金额之和；status 改成 refunded，
	//         escrow 减 left，refunded 加 left，返回 left。
	return 0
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
	// TODO 8：红包不在进行中，直接返回空结果。
	// TODO 9：遍历 Cache.ListClaimed()。先查库：Store.ListClaims() 里已有记录的跳过。
	// TODO 10：now-At 小于 ClaimOrphanGrace 的算在途：Pending = true，别的都不动。
	// TODO 11：Cache.LockForRepair(uid, Raw) 返回 false 时 Pending = true 并跳过；返回 true 再 Store.ClaimTx 补发，成功则 Repaired++。
	// TODO 12：ClaimTx 返回 ErrEnded 就结束循环；其他错误再查一次 GetClaim，库里没有才记 Pending = true。
	return ReconcileResult{}
}

// Compensate 慢请求的领取事务报错后走这里，txErr 是事务的错误。
func (s *Service) Compensate(userID uint, amount int64, txErr error) (int64, error) {
	// TODO 13：先 Store.GetClaim，库里有记录就返回库里的金额和 nil。
	// TODO 14：txErr 是 ErrEnded 时不回补，返回 0 和 txErr。
	// TODO 15：调用 Cache.Rollback。返回 ErrClaimRepairing 时再查一次 GetClaim，有记录就按成功返回。
	// TODO 16：其余情况返回 0 和 txErr。
	return 0, nil
}

// Expire 过期回收：先补孤儿，再退剩余，返回本次退给发包人的金额。
func (s *Service) Expire(now int64) (int64, error) {
	// TODO 17：now < ExpireAt 返回 ErrNotExpired；红包已不在进行中，返回 0 和 nil。
	// TODO 18：先 Reconcile。还有 Pending 且过期不足 RefundHold，返回 0 和 ErrRefundHeld。
	// TODO 19：再 Store.RefundLeft，然后 Cache.ReleaseLeft，返回退款金额和 nil。
	return 0, nil
}
