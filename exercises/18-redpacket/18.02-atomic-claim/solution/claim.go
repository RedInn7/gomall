//go:build exercise

package atomicclaim

import (
	"errors"
	"fmt"
	"sync"
)

var (
	ErrRedPacketDrained      = errors.New("红包已抢完")
	ErrRedPacketAlreadyTaken = errors.New("已领取过本红包")
	ErrRedPacketEnded        = errors.New("红包已结束")
)

// Pool 模拟一个红包在 Redis 里的两个 key。
type Pool struct {
	mu      sync.Mutex
	amounts []int64         // redpacket:{id}:amounts，还没被抢的份额，下标 0 是 LIST 头部
	claimed map[uint]string // redpacket:{id}:claimed，userID -> "金额:unix 秒"
}

// PoolSnapshot 是 Pool 的副本，改它不影响 Pool。
type PoolSnapshot struct {
	Amounts []int64
	Claimed map[uint]string
}

func NewPool(amounts []int64) *Pool {
	return &Pool{amounts: append([]int64(nil), amounts...), claimed: make(map[uint]string)}
}

func (p *Pool) Snapshot() PoolSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	claimed := make(map[uint]string, len(p.claimed))
	for uid, mark := range p.claimed {
		claimed[uid] = mark
	}
	return PoolSnapshot{Amounts: append([]int64(nil), p.amounts...), Claimed: claimed}
}

// Claim 对应抢包 Lua：去重、弹出一份、记名单，三步一次做完。
func (p *Pool) Claim(userID uint, now int64) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.claimed[userID]; ok {
		return 0, ErrRedPacketAlreadyTaken
	}
	if len(p.amounts) == 0 {
		return 0, ErrRedPacketDrained
	}
	amount := p.amounts[0]
	p.amounts = p.amounts[1:]
	p.claimed[userID] = fmt.Sprintf("%d:%d", amount, now)
	return amount, nil
}

// Rollback 对应回补 Lua：把 amount 放回 LIST 头部，并擦掉名单上这个人。
func (p *Pool) Rollback(userID uint, amount int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.claimed[userID]; !ok {
		return // 已经回补过
	}
	p.amounts = append([]int64{amount}, p.amounts...)
	delete(p.claimed, userID)
}

// DB 是 Service 用到的两个数据库操作，测试会注入各种故障。
type DB interface {
	// ClaimTx 写领取记录并给用户入账。返回 error 不代表一定没提交。
	ClaimTx(userID uint, amount int64) error
	// GetClaim 查领取记录。查不到返回 found=false、err=nil；查询本身失败返回 err。
	GetClaim(userID uint) (amount int64, found bool, err error)
}

type Service struct {
	pool *Pool
	db   DB
}

func NewService(pool *Pool, db DB) *Service { return &Service{pool: pool, db: db} }

// Claim 抢一份红包并落库，返回到账金额。
func (s *Service) Claim(userID uint, now int64) (int64, error) {
	amount, err := s.pool.Claim(userID, now)
	if err != nil {
		return 0, err
	}
	txErr := s.db.ClaimTx(userID, amount)
	if txErr == nil {
		return amount, nil
	}

	// 报错不等于没提交，先查库再决定
	existing, found, qErr := s.db.GetClaim(userID)
	switch {
	case qErr != nil:
		// 查不清楚：不回补，名单留着给对账
	case found:
		return existing, nil
	case errors.Is(txErr, ErrRedPacketEnded):
		// 剩余金额已经退给发包人，这份不能再放回去
	default:
		s.pool.Rollback(userID, amount)
	}
	return 0, txErr
}
