//go:build exercise

package escrowclearing

import (
	"errors"
	"sync"
	"time"
)

var (
	ErrGroupNotFound       = errors.New("group not found")
	ErrGroupNotJoinable    = errors.New("group not joinable")
	ErrUserNotFound        = errors.New("user not found")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrOrderMissing        = errors.New("member order missing")
	ErrOrderState          = errors.New("member order is not WaitGroup")
	ErrStockShort          = errors.New("not enough stock for every member")
	ErrDuplicateEntry      = errors.New("duplicate (ref_order_id, direction, biz_type)")
	ErrDuplicateClearing   = errors.New("duplicate clearing for order")
	ErrInjectedFailure     = errors.New("injected ledger failure")
)

const (
	GroupOpen    = "open"
	GroupSuccess = "success"
	GroupExpired = "expired"
	GroupClosed  = "closed"

	MemberJoined  = "joined"
	MemberSucceed = "succeed"

	OrderWaitGroup = "WaitGroup"
	OrderWaitShip  = "WaitShip"
	OrderClosed    = "Closed"

	DirectionDebit  = "debit"
	DirectionCredit = "credit"

	AccountUserWallet     = "user_wallet"
	AccountGroupbuyEscrow = "groupbuy_escrow" // 参团已扣款、尚未成团的钱
	AccountMerchantEscrow = "merchant_escrow" // 已成交、尚未完成履约的钱

	BizGroupBuyPay    = "groupbuy_pay"
	BizGroupBuySettle = "groupbuy_settle"

	ClearingCleared = "cleared"
)

type Member struct {
	UserID  uint
	OrderID uint
	Status  string
}

type Group struct {
	ID           uint
	ProductID    uint
	SellerID     uint
	PriceCents   int64
	TargetCount  int
	CurrentCount int
	Status       string
	ExpireAt     time.Time
	Members      []Member
}

type Order struct {
	ID         uint
	BuyerID    uint
	SellerID   uint
	ProductID  uint
	MoneyCents int64
	Status     string
}

// Clearing 清算单：记录这张订单有多少钱停在商户托管，订单完成后据此结算给卖家。
type Clearing struct {
	OrderID    uint
	BuyerID    uint
	SellerID   uint
	GrossCents int64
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
	Wallets   map[uint]int64
	Stock     map[uint]int // 商品表库存，成团时才扣
	Groups    map[uint]Group
	Orders    map[uint]Order
	Clearings map[uint]Clearing
	Entries   []Entry

	failAtEntry int // 测试用：写到第几条流水时报错，0 表示不报错
}

func (st *State) clone() *State {
	out := &State{
		Wallets:     make(map[uint]int64, len(st.Wallets)),
		Stock:       make(map[uint]int, len(st.Stock)),
		Groups:      make(map[uint]Group, len(st.Groups)),
		Orders:      make(map[uint]Order, len(st.Orders)),
		Clearings:   make(map[uint]Clearing, len(st.Clearings)),
		Entries:     append([]Entry(nil), st.Entries...),
		failAtEntry: st.failAtEntry,
	}
	for k, v := range st.Wallets {
		out.Wallets[k] = v
	}
	for k, v := range st.Stock {
		out.Stock[k] = v
	}
	for k, v := range st.Groups {
		v.Members = append([]Member(nil), v.Members...)
		out.Groups[k] = v
	}
	for k, v := range st.Orders {
		out.Orders[k] = v
	}
	for k, v := range st.Clearings {
		out.Clearings[k] = v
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
	for _, old := range st.Entries {
		if old.RefOrderID == e.RefOrderID && old.Direction == e.Direction && old.BizType == e.BizType {
			return ErrDuplicateEntry
		}
	}
	st.Entries = append(st.Entries, e)
	return nil
}

// CreateClearing 新建清算单，一张订单只能有一张。
func (st *State) CreateClearing(c Clearing) error {
	if _, ok := st.Clearings[c.OrderID]; ok {
		return ErrDuplicateClearing
	}
	st.Clearings[c.OrderID] = c
	return nil
}

type Store struct {
	mu        sync.Mutex
	db        *State
	nextOrder uint
}

func NewStore(wallets map[uint]int64, stock map[uint]int, groups ...Group) *Store {
	st := &State{Wallets: wallets, Stock: stock, Groups: make(map[uint]Group)}
	for _, g := range groups {
		st.Groups[g.ID] = g
	}
	return &Store{db: st.clone(), nextOrder: 100}
}

// Transaction 在一份副本上执行 fn：返回 nil 就整体提交，返回错误就整体丢弃。
// 整个过程持锁，fn 里只能用 tx，不能再调用 Store 的方法。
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

// Join 参团：建订单、占名额、写成员、收款，全在一个事务里。成团由 MarkGroupSuccess 负责。
func (s *Store) Join(groupID, userID uint) (uint, error) {
	var orderID uint
	err := s.Transaction(func(tx *State) error {
		g, ok := tx.Groups[groupID]
		if !ok {
			return ErrGroupNotFound
		}
		if g.Status != GroupOpen || g.CurrentCount >= g.TargetCount {
			return ErrGroupNotJoinable
		}
		s.nextOrder++
		orderID = s.nextOrder
		tx.Orders[orderID] = Order{
			ID: orderID, BuyerID: userID, SellerID: g.SellerID, ProductID: g.ProductID,
			MoneyCents: g.PriceCents, Status: OrderWaitGroup,
		}
		g.CurrentCount++
		g.Members = append(g.Members, Member{UserID: userID, OrderID: orderID, Status: MemberJoined})
		tx.Groups[groupID] = g
		return CollectToEscrow(tx, userID, g.PriceCents, orderID)
	})
	if err != nil {
		return 0, err
	}
	return orderID, nil
}

// CollectToEscrow 参团收款：成员钱包扣款，钱进拼团托管。由 Join 在事务内调用。
func CollectToEscrow(tx *State, userID uint, amountCents int64, refOrderID uint) error {
	balance, ok := tx.Wallets[userID]
	if !ok {
		return ErrUserNotFound
	}
	if balance < amountCents {
		return ErrInsufficientBalance
	}
	after := balance - amountCents
	tx.Wallets[userID] = after
	if err := tx.AppendEntry(Entry{
		UserID: userID, Account: AccountUserWallet, Direction: DirectionDebit, AmountCents: amountCents,
		RefOrderID: refOrderID, BalanceAfterCents: after, BizType: BizGroupBuyPay,
	}); err != nil {
		return err
	}
	return tx.AppendEntry(Entry{
		Account: AccountGroupbuyEscrow, Direction: DirectionCredit, AmountCents: amountCents,
		RefOrderID: refOrderID, BizType: BizGroupBuyPay,
	})
}

// ClearToMerchantEscrow 把一张订单的钱从拼团托管转进商户托管，并建清算单。不碰卖家钱包。
func ClearToMerchantEscrow(tx *State, o Order) error {
	if err := tx.CreateClearing(Clearing{
		OrderID: o.ID, BuyerID: o.BuyerID, SellerID: o.SellerID,
		GrossCents: o.MoneyCents, Status: ClearingCleared,
	}); err != nil {
		return err
	}
	if err := tx.AppendEntry(Entry{
		Account: AccountGroupbuyEscrow, Direction: DirectionDebit, AmountCents: o.MoneyCents,
		RefOrderID: o.ID, BizType: BizGroupBuySettle,
	}); err != nil {
		return err
	}
	return tx.AppendEntry(Entry{
		Account: AccountMerchantEscrow, Direction: DirectionCredit, AmountCents: o.MoneyCents,
		RefOrderID: o.ID, BizType: BizGroupBuySettle,
	})
}

// MarkGroupSuccess 成团清算。返回本次调用是否真的把团从 open 推进到 success。
func (s *Store) MarkGroupSuccess(groupID uint) (bool, error) {
	switched := false
	err := s.Transaction(func(tx *State) error {
		g, ok := tx.Groups[groupID]
		if !ok {
			return ErrGroupNotFound
		}
		if g.Status != GroupOpen || g.CurrentCount < g.TargetCount {
			return nil // 没抢到状态：别人已经处理过，或者还没满员
		}
		g.Status = GroupSuccess

		for i, m := range g.Members {
			o, ok := tx.Orders[m.OrderID]
			if !ok {
				return ErrOrderMissing
			}
			if tx.Stock[o.ProductID] < 1 {
				return ErrStockShort
			}
			tx.Stock[o.ProductID]--
			if err := ClearToMerchantEscrow(tx, o); err != nil {
				return err
			}
			if o.Status != OrderWaitGroup {
				return ErrOrderState
			}
			o.Status = OrderWaitShip
			tx.Orders[o.ID] = o
			g.Members[i].Status = MemberSucceed
		}
		tx.Groups[groupID] = g
		switched = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return switched, nil
}
