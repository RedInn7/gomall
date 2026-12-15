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
	// TODO 1：整个过程放在 p.mu 的同一次加锁里，中间不能放开。
	// TODO 2：先去重：userID 已在 claimed 里，返回 ErrRedPacketAlreadyTaken。
	// TODO 3：再看份额：amounts 空了，返回 ErrRedPacketDrained，不能留下名单。
	// TODO 4：从 amounts 头部弹出一份，名单写成 "金额:now"，例如 "3000:1732449600"，返回金额。
	_ = fmt.Sprintf // 写完 TODO 4 后删掉这行
	return 0, nil
}

// Rollback 对应回补 Lua：把 amount 放回 LIST 头部，并擦掉名单上这个人。
func (p *Pool) Rollback(userID uint, amount int64) {
	// TODO 5：名单上已经没有这个人，说明回补过了，什么都不做。
	// TODO 6：否则在同一次加锁里把 amount 放回 amounts 头部，并删除名单上这个人。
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
	// TODO 7：调用 s.pool.Claim，失败就直接返回它的错误，不碰数据库。
	// TODO 8：调用 s.db.ClaimTx，成功就返回抢到的金额。
	// TODO 9：ClaimTx 报错后先调用 s.db.GetClaim 查库，按下面的顺序判断：
	//         查询也报错 -> 不回补；库里有记录 -> 返回库里的金额和 nil；
	//         错误是 ErrRedPacketEnded -> 不回补；其余 -> s.pool.Rollback。
	// TODO 10：除“库里有记录”以外，都返回 0 和 ClaimTx 的原始错误。
	return 0, nil
}
