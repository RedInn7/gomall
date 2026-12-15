//go:build exercise

package dissolverefund

import (
	"errors"
	"sync"
)

var (
	ErrGroupNotFound       = errors.New("group not found")
	ErrGroupNotJoinable    = errors.New("group not joinable")
	ErrGroupClosed         = errors.New("group already finished") // 81004
	ErrUserNotFound        = errors.New("user not found")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrDuplicateEntry      = errors.New("duplicate (ref_order_id, direction, biz_type)")
	ErrInjectedFailure     = errors.New("injected ledger failure")
)

const (
	GroupOpen    = "open"
	GroupSuccess = "success"
	GroupExpired = "expired" // 超时散团
	GroupClosed  = "closed"  // 人工关团

	MemberJoined   = "joined"
	MemberSucceed  = "succeed"
	MemberRefunded = "refunded"

	OrderWaitGroup = "WaitGroup"
	OrderWaitShip  = "WaitShip"
	OrderClosed    = "Closed"

	DirectionDebit  = "debit"
	DirectionCredit = "credit"

	AccountUserWallet     = "user_wallet"
	AccountGroupbuyEscrow = "groupbuy_escrow"
	AccountMerchantEscrow = "merchant_escrow"

	BizGroupBuyPay    = "groupbuy_pay"
	BizGroupBuySettle = "groupbuy_settle"
	BizGroupBuyRefund = "groupbuy_refund"
)

type Member struct {
	UserID  uint
	OrderID uint
	Status  string
}

type Group struct {
	ID           uint
	PriceCents   int64
	TargetCount  int
	CurrentCount int
	Status       string
	Members      []Member
}

type Order struct {
	ID         uint
	BuyerID    uint
	MoneyCents int64
	Status     string
}

// Entry 一条不可变流水。系统账户 UserID 为 0，BalanceAfterCents 也记 0。
type Entry struct {
	UserID            uint
	Account           string
	Direction         string
	AmountCents       int64
	RefOrderID        uint
	BalanceAfterCents int64
	BizType           string
}

// State 是整个“数据库”。事务里改的是它的副本，提交时才整体换上去。
type State struct {
	Wallets map[uint]int64
	Groups  map[uint]Group
	Orders  map[uint]Order
	Entries []Entry
	Events  []uint // outbox 里的 groupbuy.expired 事件，内容是团 ID

	failAtEntry int // 测试用：写到第几条流水时报错，0 表示不报错
}

// Inventory 模拟 Redis 里的库存桶。它不在数据库事务里，事务回滚时不会跟着恢复。
type Inventory struct {
	Available int
	Reserved  int
	Sold      int
}

func (st *State) clone() *State {
	out := &State{
		Wallets:     make(map[uint]int64, len(st.Wallets)),
		Groups:      make(map[uint]Group, len(st.Groups)),
		Orders:      make(map[uint]Order, len(st.Orders)),
		Entries:     append([]Entry(nil), st.Entries...),
		Events:      append([]uint(nil), st.Events...),
		failAtEntry: st.failAtEntry,
	}
	for k, v := range st.Wallets {
		out.Wallets[k] = v
	}
	for k, v := range st.Groups {
		v.Members = append([]Member(nil), v.Members...)
		out.Groups[k] = v
	}
	for k, v := range st.Orders {
		out.Orders[k] = v
	}
	return out
}

// AppendEntry 追加一条流水。同一订单、同一方向、同一 biz_type 只能有一条，
// 重复时返回 ErrDuplicateEntry，相当于撞上流水表的唯一索引。
func (st *State) AppendEntry(e Entry) error {
	if st.failAtEntry > 0 && len(st.Entries)+1 == st.failAtEntry {
		st.failAtEntry = 0 // 只坏这一次，后面的写入照常
		return ErrInjectedFailure
	}
	if st.HasEntry(e.RefOrderID, e.Direction, e.BizType) {
		return ErrDuplicateEntry
	}
	st.Entries = append(st.Entries, e)
	return nil
}

// HasEntry 查询某张订单、某个方向、某个 biz_type 的流水是否已经存在。
func (st *State) HasEntry(refOrderID uint, direction, bizType string) bool {
	for _, e := range st.Entries {
		if e.RefOrderID == refOrderID && e.Direction == direction && e.BizType == bizType {
			return true
		}
	}
	return false
}

type Store struct {
	mu        sync.Mutex
	db        *State
	nextOrder uint

	invMu sync.Mutex
	inv   Inventory
}

func NewStore(wallets map[uint]int64, inv Inventory, groups ...Group) *Store {
	st := &State{Wallets: wallets, Groups: make(map[uint]Group)}
	for _, g := range groups {
		st.Groups[g.ID] = g
	}
	return &Store{db: st.clone(), inv: inv, nextOrder: 100}
}

// Transaction 在一份副本上执行 fn：返回 nil 就整体提交，返回错误就整体丢弃。
// 整个过程持有数据库锁，fn 里只能改 tx，不能再调用 Transaction 或 Snapshot。
func (s *Store) Transaction(fn func(tx *State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx := s.db.clone()
	if err := fn(tx); err != nil {
		return err
	}
	s.db = tx
	return nil
}

func (s *Store) Snapshot() *State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.clone()
}

func (s *Store) InventorySnapshot() Inventory {
	s.invMu.Lock()
	defer s.invMu.Unlock()
	return s.inv
}

// ReleaseReservation 把 1 件预占退回可售。它立刻生效，不会随事务回滚；
// 只要 Reserved 还有余量就会放，不知道放的是谁的预占。
func (s *Store) ReleaseReservation() {
	s.invMu.Lock()
	defer s.invMu.Unlock()
	if s.inv.Reserved > 0 {
		s.inv.Reserved--
		s.inv.Available++
	}
}

func (s *Store) commitReservation() {
	s.invMu.Lock()
	defer s.invMu.Unlock()
	s.inv.Reserved--
	s.inv.Sold++
}

// Join 参团：预占 1 件库存，事务内建订单、写成员、收款进拼团托管。
func (s *Store) Join(groupID, userID uint) (uint, error) {
	s.invMu.Lock()
	s.inv.Available--
	s.inv.Reserved++
	s.invMu.Unlock()

	var id uint
	err := s.Transaction(func(tx *State) error {
		g, ok := tx.Groups[groupID]
		if !ok {
			return ErrGroupNotFound
		}
		if g.Status != GroupOpen || g.CurrentCount >= g.TargetCount {
			return ErrGroupNotJoinable
		}
		if tx.Wallets[userID] < g.PriceCents {
			return ErrInsufficientBalance
		}
		s.nextOrder++
		id = s.nextOrder
		tx.Orders[id] = Order{ID: id, BuyerID: userID, MoneyCents: g.PriceCents, Status: OrderWaitGroup}
		g.CurrentCount++
		g.Members = append(g.Members, Member{UserID: userID, OrderID: id, Status: MemberJoined})
		tx.Groups[groupID] = g
		tx.Wallets[userID] -= g.PriceCents
		if err := tx.AppendEntry(Entry{userID, AccountUserWallet, DirectionDebit, g.PriceCents, id, tx.Wallets[userID], BizGroupBuyPay}); err != nil {
			return err
		}
		return tx.AppendEntry(Entry{0, AccountGroupbuyEscrow, DirectionCredit, g.PriceCents, id, 0, BizGroupBuyPay})
	})
	if err != nil {
		s.ReleaseReservation()
		return 0, err
	}
	return id, nil
}

// MarkGroupSuccess 是 17.02 成团清算的精简版（省略商品表库存和清算单），用来和散团竞争。
func (s *Store) MarkGroupSuccess(groupID uint) (bool, error) {
	sold := 0
	err := s.Transaction(func(tx *State) error {
		g, ok := tx.Groups[groupID]
		if !ok {
			return ErrGroupNotFound
		}
		if g.Status != GroupOpen || g.CurrentCount < g.TargetCount {
			return nil
		}
		g.Status = GroupSuccess
		for i, m := range g.Members {
			o := tx.Orders[m.OrderID]
			if err := tx.AppendEntry(Entry{0, AccountGroupbuyEscrow, DirectionDebit, o.MoneyCents, o.ID, 0, BizGroupBuySettle}); err != nil {
				return err
			}
			if err := tx.AppendEntry(Entry{0, AccountMerchantEscrow, DirectionCredit, o.MoneyCents, o.ID, 0, BizGroupBuySettle}); err != nil {
				return err
			}
			o.Status = OrderWaitShip
			tx.Orders[o.ID] = o
			g.Members[i].Status = MemberSucceed
		}
		tx.Groups[groupID] = g
		sold = len(g.Members)
		return nil
	})
	if err != nil {
		return false, err
	}
	for i := 0; i < sold; i++ {
		s.commitReservation()
	}
	return sold > 0, nil
}

// ExpireGroup 超时散团，由定时任务调用。团已经结束时什么也不做。
func (s *Store) ExpireGroup(groupID uint) error {
	_, err := s.Dissolve(groupID, GroupExpired)
	return err
}

// CloseGroup 人工关团，由运营调用。团已经结束时要告诉运营。
func (s *Store) CloseGroup(groupID uint) error {
	switched, err := s.Dissolve(groupID, GroupClosed)
	if err == nil && !switched {
		return ErrGroupClosed
	}
	return err
}

// RefundFromEscrow 把一张订单的托管款退回成员钱包。已经退过就直接返回 nil。
func RefundFromEscrow(tx *State, userID uint, amountCents int64, refOrderID uint) error {
	if tx.HasEntry(refOrderID, DirectionCredit, BizGroupBuyRefund) {
		return nil
	}
	if err := tx.AppendEntry(Entry{
		Account: AccountGroupbuyEscrow, Direction: DirectionDebit, AmountCents: amountCents,
		RefOrderID: refOrderID, BizType: BizGroupBuyRefund,
	}); err != nil {
		return err
	}
	balance, ok := tx.Wallets[userID]
	if !ok {
		return ErrUserNotFound
	}
	after := balance + amountCents
	tx.Wallets[userID] = after
	return tx.AppendEntry(Entry{
		UserID: userID, Account: AccountUserWallet, Direction: DirectionCredit, AmountCents: amountCents,
		RefOrderID: refOrderID, BalanceAfterCents: after, BizType: BizGroupBuyRefund,
	})
}

// Dissolve 散团（toStatus=expired）或关团（toStatus=closed）。
// 返回本次调用是否真的把团从 open 改成了 toStatus。
func (s *Store) Dissolve(groupID uint, toStatus string) (bool, error) {
	switched, closedCount := false, 0
	err := s.Transaction(func(tx *State) error {
		g, ok := tx.Groups[groupID]
		if !ok {
			return ErrGroupNotFound
		}
		if g.Status != GroupOpen {
			return nil // 没抢到状态：成团或另一次散团已经处理过
		}
		switched = true
		g.Status = toStatus

		for i, m := range g.Members {
			g.Members[i].Status = MemberRefunded
			o, ok := tx.Orders[m.OrderID]
			if !ok || o.Status != OrderWaitGroup {
				continue // 这张单不是我关的，它的预占也不归我放
			}
			o.Status = OrderClosed
			tx.Orders[o.ID] = o
			closedCount++
			if err := RefundFromEscrow(tx, o.BuyerID, o.MoneyCents, o.ID); err != nil {
				return err
			}
		}
		tx.Groups[groupID] = g
		tx.Events = append(tx.Events, groupID)
		return nil
	})
	if err != nil {
		return false, err
	}
	for i := 0; i < closedCount; i++ {
		s.ReleaseReservation()
	}
	return switched, nil
}

// HandleExpiredEvent 消费 groupbuy.expired：给漏退的订单补退款，重投多少次都不多退。
func (s *Store) HandleExpiredEvent(groupID uint) error {
	return s.Transaction(func(tx *State) error {
		g, ok := tx.Groups[groupID]
		if !ok || (g.Status != GroupExpired && g.Status != GroupClosed) {
			return nil
		}
		for _, m := range g.Members {
			o, ok := tx.Orders[m.OrderID]
			if !ok {
				continue
			}
			if err := RefundFromEscrow(tx, o.BuyerID, o.MoneyCents, o.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
