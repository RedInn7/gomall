//go:build exercise

package orphanrepair

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// 本文件是已经写好的内存模型，不需要修改。

// Cache 模拟一个红包在 Redis 里的两个 key。每个方法相当于一段 Lua，自己加锁、一次做完。
type Cache struct {
	mu      sync.Mutex
	amounts []int64         // 还没被抢的份额，下标 0 是 LIST 头部
	claimed map[uint]string // userID -> "金额:unix 秒[:r]"
}

func NewCache(amounts []int64) *Cache {
	return &Cache{amounts: append([]int64(nil), amounts...), claimed: make(map[uint]string)}
}

// Claim 抢一份：去重、弹出、记名单。
func (c *Cache) Claim(userID uint, now int64) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.claimed[userID]; ok {
		return 0, ErrAlreadyTaken
	}
	if len(c.amounts) == 0 {
		return 0, ErrDrained
	}
	amount := c.amounts[0]
	c.amounts = c.amounts[1:]
	c.claimed[userID] = fmt.Sprintf("%d:%d", amount, now)
	return amount, nil
}

// Mark 是解析后的一条名单项。
type Mark struct {
	Amount int64
	At     int64  // 抢到的时间，unix 秒
	Raw    string // 原始值，LockForRepair 比较用
}

// ListClaimed 返回整份名单的副本。
func (c *Cache) ListClaimed() map[uint]Mark {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[uint]Mark, len(c.claimed))
	for uid, raw := range c.claimed {
		parts := strings.Split(raw, ":")
		amount, _ := strconv.ParseInt(parts[0], 10, 64)
		at, _ := strconv.ParseInt(parts[1], 10, 64)
		out[uid] = Mark{Amount: amount, At: at, Raw: raw}
	}
	return out
}

// ReleaseLeft 清掉没被抢的份额，退款之后调用。
func (c *Cache) ReleaseLeft() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.amounts = nil
}

type CacheSnapshot struct {
	Amounts []int64
	Claimed map[uint]string
}

func (c *Cache) Snapshot() CacheSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	claimed := make(map[uint]string, len(c.claimed))
	for uid, raw := range c.claimed {
		claimed[uid] = raw
	}
	return CacheSnapshot{Amounts: append([]int64(nil), c.amounts...), Claimed: claimed}
}

const (
	StatusActive   = "active"
	StatusFinished = "finished"
	StatusRefunded = "refunded"
)

// Store 模拟 MySQL 里的红包主表、领取表和托管账户。每个方法相当于一个事务。
type Store struct {
	mu        sync.Mutex
	total     int64
	remaining int
	expireAt  int64
	status    string
	claims    map[uint]int64 // 领取记录，userID 唯一，金额同时进了领取人钱包
	escrow    int64          // 托管账户余额
	refunded  int64          // 已退回发包人的金额

	// 测试用的插入点：onClaimTx 在领取事务开始前调用，返回 error 表示事务没提交；
	// onGetClaim 在 GetClaim 读完之后调用。
	onClaimTx  func(userID uint) error
	onGetClaim func(userID uint)
}

func NewStore(total int64, count int, expireAt int64) *Store {
	return &Store{total: total, remaining: count, expireAt: expireAt, status: StatusActive,
		claims: make(map[uint]int64), escrow: total}
}

// ClaimTx 领取事务：写领取记录、剩余份数减一、托管转给领取人，最后一份领完置为 finished。
// 已有记录返回 ErrDuplicateClaim，红包不在进行中返回 ErrEnded，两种情况都不动钱。
func (d *Store) ClaimTx(userID uint, amount int64) error {
	if d.onClaimTx != nil {
		if err := d.onClaimTx(userID); err != nil {
			return err
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.claims[userID]; ok {
		return ErrDuplicateClaim
	}
	if d.status != StatusActive || d.remaining == 0 {
		return ErrEnded
	}
	d.claims[userID] = amount
	d.remaining--
	d.escrow -= amount
	if d.remaining == 0 {
		d.status = StatusFinished
	}
	return nil
}

// GetClaim 查一个人的领取记录。
func (d *Store) GetClaim(userID uint) (int64, bool) {
	d.mu.Lock()
	amount, ok := d.claims[userID]
	d.mu.Unlock()
	if d.onGetClaim != nil {
		d.onGetClaim(userID)
	}
	return amount, ok
}

// ListClaims 返回全部领取记录的副本。
func (d *Store) ListClaims() map[uint]int64 {
	return d.Snapshot().Claims
}

func (d *Store) Status() string { return d.Snapshot().Status }

func (d *Store) ExpireAt() int64 { return d.expireAt }

type StoreSnapshot struct {
	Status    string
	Remaining int
	Escrow    int64
	Refunded  int64
	Claims    map[uint]int64
}

func (d *Store) Snapshot() StoreSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	claims := make(map[uint]int64, len(d.claims))
	for uid, amount := range d.claims {
		claims[uid] = amount
	}
	return StoreSnapshot{Status: d.status, Remaining: d.remaining, Escrow: d.escrow, Refunded: d.refunded, Claims: claims}
}
