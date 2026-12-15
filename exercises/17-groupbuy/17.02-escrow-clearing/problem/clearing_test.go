//go:build exercise

package escrowclearing

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	leader = uint(1)
	seller = uint(2)
	buyer  = uint(3)
	price  = int64(8000) // 80 元
)

func openGroup(target int) Group {
	return Group{
		ID: 1, ProductID: 7, SellerID: seller, PriceCents: price, TargetCount: target, Status: GroupOpen,
		ExpireAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), // 早就过期：成团不看截止时间
	}
}

func newStore(target, stock int) *Store {
	return NewStore(map[uint]int64{leader: 100_000, seller: 0, buyer: 100_000}, map[uint]int{7: stock}, openGroup(target))
}

func mustJoin(t *testing.T, s *Store, userIDs ...uint) []uint {
	t.Helper()
	var orders []uint
	for _, userID := range userIDs {
		id, err := s.Join(1, userID)
		if err != nil {
			t.Fatalf("user %d join: %v", userID, err)
		}
		orders = append(orders, id)
	}
	return orders
}

// net 返回账户的 credit 合计减 debit 合计。
func net(st *State, account string) int64 {
	var total int64
	for _, e := range st.Entries {
		if e.Account != account {
			continue
		}
		if e.Direction == DirectionCredit {
			total += e.AmountCents
		} else {
			total -= e.AmountCents
		}
	}
	return total
}

// assertBalanced 每张订单的每个 biz_type 都要一借一贷、金额相等；钱包加托管总额不变。
func assertBalanced(t *testing.T, st *State) {
	t.Helper()
	type key struct {
		ref uint
		biz string
	}
	sums, rows := map[key]int64{}, map[key]int{}
	for _, e := range st.Entries {
		k := key{e.RefOrderID, e.BizType}
		rows[k]++
		if e.Direction == DirectionDebit {
			sums[k] -= e.AmountCents
		} else {
			sums[k] += e.AmountCents
		}
	}
	for k, sum := range sums {
		if sum != 0 || rows[k] != 2 {
			t.Fatalf("订单 %d 的 %s 有 %d 条流水，借贷差 %d", k.ref, k.biz, rows[k], sum)
		}
	}
	total := net(st, AccountGroupbuyEscrow) + net(st, AccountMerchantEscrow)
	for _, balance := range st.Wallets {
		total += balance
	}
	if total != 200_000 {
		t.Fatalf("钱包加托管合计 %d, want 200000", total)
	}
}

func assertUnchanged(t *testing.T, before, after *State) {
	t.Helper()
	before.failAtEntry, after.failAtEntry = 0, 0
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("失败后数据变了\nbefore=%+v\nafter =%+v", before, after)
	}
}

func edit(t *testing.T, s *Store, fn func(tx *State)) {
	t.Helper()
	if err := s.Transaction(func(tx *State) error { fn(tx); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestJoinMovesMoneyIntoGroupbuyEscrow(t *testing.T) {
	s := newStore(2, 5)
	id := mustJoin(t, s, leader)[0]
	st := s.Snapshot()
	want := []Entry{
		{leader, AccountUserWallet, DirectionDebit, 8000, id, 92_000, BizGroupBuyPay},
		{0, AccountGroupbuyEscrow, DirectionCredit, 8000, id, 0, BizGroupBuyPay},
	}
	if st.Wallets[leader] != 92_000 || !reflect.DeepEqual(st.Entries, want) {
		t.Fatalf("wallet=%d entries=%+v", st.Wallets[leader], st.Entries)
	}
	if st.Wallets[seller] != 0 || net(st, AccountMerchantEscrow) != 0 || st.Orders[id].Status != OrderWaitGroup {
		t.Fatalf("没成团就动了卖家或订单: %+v", st)
	}
	assertBalanced(t, st)
}

func TestJoinFailureLeavesNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		userID uint
		setup  func(tx *State)
		want   error
	}{
		{"余额差 1 分", buyer, func(tx *State) { tx.Wallets[buyer] = price - 1 }, ErrInsufficientBalance},
		{"用户没有钱包", 404, func(*State) {}, ErrUserNotFound},
		{"第一条流水写失败", buyer, func(tx *State) { tx.failAtEntry = 1 }, ErrInjectedFailure},
		{"第二条流水写失败", buyer, func(tx *State) { tx.failAtEntry = 2 }, ErrInjectedFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(2, 5)
			edit(t, s, tc.setup)
			before := s.Snapshot()
			if _, err := s.Join(1, tc.userID); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			assertUnchanged(t, before, s.Snapshot())
		})
	}
}

func TestJoinAllowsExactBalance(t *testing.T) {
	s := newStore(2, 5)
	edit(t, s, func(tx *State) { tx.Wallets[buyer] = price })
	mustJoin(t, s, buyer)
	st := s.Snapshot()
	if st.Wallets[buyer] != 0 || net(st, AccountGroupbuyEscrow) != price {
		t.Fatalf("wallet=%d escrow=%d", st.Wallets[buyer], net(st, AccountGroupbuyEscrow))
	}
}

// 同一订单收款两次会撞流水唯一索引，钱包不能被扣第二次。
func TestCollectTwiceForSameOrderRollsBack(t *testing.T) {
	s := newStore(2, 5)
	id := mustJoin(t, s, buyer)[0]
	before := s.Snapshot()
	err := s.Transaction(func(tx *State) error { return CollectToEscrow(tx, buyer, price, id) })
	if !errors.Is(err, ErrDuplicateEntry) {
		t.Fatalf("err = %v, want ErrDuplicateEntry", err)
	}
	assertUnchanged(t, before, s.Snapshot())
}

// 2 人团、80 元：成团后两笔钱都在商户托管，卖家钱包仍是 0。
func TestSuccessClearsToMerchantEscrowNotSeller(t *testing.T) {
	s := newStore(2, 5)
	ids := mustJoin(t, s, leader, buyer)
	if ok, err := s.MarkGroupSuccess(1); err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	st := s.Snapshot()
	if st.Wallets[seller] != 0 {
		t.Fatalf("成团不能给卖家钱包打钱, balance=%d", st.Wallets[seller])
	}
	if g, m := net(st, AccountGroupbuyEscrow), net(st, AccountMerchantEscrow); g != 0 || m != 16_000 {
		t.Fatalf("groupbuy_escrow=%d merchant_escrow=%d, want 0/16000", g, m)
	}
	wantEntries := []Entry{
		{0, AccountGroupbuyEscrow, DirectionDebit, 8000, ids[0], 0, BizGroupBuySettle},
		{0, AccountMerchantEscrow, DirectionCredit, 8000, ids[0], 0, BizGroupBuySettle},
		{0, AccountGroupbuyEscrow, DirectionDebit, 8000, ids[1], 0, BizGroupBuySettle},
		{0, AccountMerchantEscrow, DirectionCredit, 8000, ids[1], 0, BizGroupBuySettle},
	}
	if len(st.Entries) != 8 || !reflect.DeepEqual(st.Entries[4:], wantEntries) {
		t.Fatalf("entries = %+v", st.Entries)
	}
	buyers := []uint{leader, buyer}
	for i, id := range ids {
		if st.Orders[id].Status != OrderWaitShip {
			t.Fatalf("order %d status=%s, want WaitShip", id, st.Orders[id].Status)
		}
		if want := (Clearing{id, buyers[i], seller, 8000, ClearingCleared}); st.Clearings[id] != want {
			t.Fatalf("clearing = %+v, want %+v", st.Clearings[id], want)
		}
		if st.Groups[1].Members[i].Status != MemberSucceed {
			t.Fatalf("member = %+v", st.Groups[1].Members[i])
		}
	}
	if st.Groups[1].Status != GroupSuccess || st.Stock[7] != 3 {
		t.Fatalf("group=%s stock=%d, want success/3", st.Groups[1].Status, st.Stock[7])
	}
	assertBalanced(t, st)
}

func TestSuccessIsNoopUnlessOpenAndFull(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(tx *State)
	}{
		{"还差一人", func(tx *State) { g := tx.Groups[1]; g.TargetCount = 3; tx.Groups[1] = g }},
		{"已成团", func(tx *State) { g := tx.Groups[1]; g.Status = GroupSuccess; tx.Groups[1] = g }},
		{"已散团", func(tx *State) { g := tx.Groups[1]; g.Status = GroupExpired; tx.Groups[1] = g }},
		{"已关团", func(tx *State) { g := tx.Groups[1]; g.Status = GroupClosed; tx.Groups[1] = g }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(2, 5)
			mustJoin(t, s, leader, buyer)
			edit(t, s, tc.setup)
			before := s.Snapshot()
			if ok, err := s.MarkGroupSuccess(1); ok || err != nil {
				t.Fatalf("ok=%v err=%v, want false/nil", ok, err)
			}
			assertUnchanged(t, before, s.Snapshot())
		})
	}
	s := newStore(2, 5)
	if ok, err := s.MarkGroupSuccess(404); ok || !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("ok=%v err=%v, want ErrGroupNotFound", ok, err)
	}
}

// 处理到第二个成员才出错，第一个成员已经做的事也要全部撤销；故障排除后重试能成团。
func TestFailureInTheMiddleRollsBackWholeGroup(t *testing.T) {
	for _, tc := range []struct {
		name           string
		breakIt, fixIt func(tx *State, second uint)
		want           error
	}{
		{"库存只够一个人",
			func(tx *State, _ uint) { tx.Stock[7] = 1 },
			func(tx *State, _ uint) { tx.Stock[7] = 2 }, ErrStockShort},
		{"第二个人的 debit 写失败",
			func(tx *State, _ uint) { tx.failAtEntry = 7 },
			func(tx *State, _ uint) { tx.failAtEntry = 0 }, ErrInjectedFailure},
		{"第二个人的 credit 写失败",
			func(tx *State, _ uint) { tx.failAtEntry = 8 },
			func(tx *State, _ uint) { tx.failAtEntry = 0 }, ErrInjectedFailure},
		{"第二张订单已被关闭",
			func(tx *State, id uint) { o := tx.Orders[id]; o.Status = OrderClosed; tx.Orders[id] = o },
			func(tx *State, id uint) { o := tx.Orders[id]; o.Status = OrderWaitGroup; tx.Orders[id] = o }, ErrOrderState},
		{"第二张订单不存在",
			func(tx *State, id uint) { delete(tx.Orders, id) },
			func(tx *State, id uint) {
				tx.Orders[id] = Order{id, buyer, seller, 7, price, OrderWaitGroup}
			}, ErrOrderMissing},
		{"第二张订单已有清算单",
			func(tx *State, id uint) { tx.Clearings[id] = Clearing{OrderID: id} },
			func(tx *State, id uint) { delete(tx.Clearings, id) }, ErrDuplicateClearing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(2, 5)
			ids := mustJoin(t, s, leader, buyer)
			edit(t, s, func(tx *State) { tc.breakIt(tx, ids[1]) })
			before := s.Snapshot()
			if ok, err := s.MarkGroupSuccess(1); ok || !errors.Is(err, tc.want) {
				t.Fatalf("ok=%v err=%v, want false/%v", ok, err, tc.want)
			}
			assertUnchanged(t, before, s.Snapshot())

			edit(t, s, func(tx *State) { tc.fixIt(tx, ids[1]) })
			if ok, err := s.MarkGroupSuccess(1); !ok || err != nil {
				t.Fatalf("重试 ok=%v err=%v, want true/nil", ok, err)
			}
			assertBalanced(t, s.Snapshot())
		})
	}
}

func TestConcurrentSuccessClearsOnce(t *testing.T) {
	const callers = 64
	s := newStore(2, 5)
	mustJoin(t, s, leader, buyer)
	var switched atomic.Int32
	start := make(chan struct{})
	errs := make([]error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			ok, err := s.MarkGroupSuccess(1)
			if ok {
				switched.Add(1)
			}
			errs[i] = err
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("第 %d 次调用: %v, 重复触发应返回 (false, nil)", i, err)
		}
	}
	st := s.Snapshot()
	if switched.Load() != 1 || len(st.Entries) != 8 || st.Stock[7] != 3 || net(st, AccountMerchantEscrow) != 16_000 {
		t.Fatalf("switched=%d entries=%d stock=%d merchant=%d", switched.Load(), len(st.Entries), st.Stock[7], net(st, AccountMerchantEscrow))
	}
	assertBalanced(t, st)
}

func TestSnapshotReturnsCopy(t *testing.T) {
	s := newStore(2, 5)
	mustJoin(t, s, leader)
	first := s.Snapshot()
	first.Wallets[leader] = 0
	first.Groups[1].Members[0].UserID = 99
	second := s.Snapshot()
	if second.Wallets[leader] == 0 || second.Groups[1].Members[0].UserID != leader {
		t.Fatalf("Snapshot 泄漏了内部数据: %+v", second)
	}
}
