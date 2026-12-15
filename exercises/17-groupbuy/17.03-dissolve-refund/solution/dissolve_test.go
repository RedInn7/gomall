//go:build exercise

package dissolverefund

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	leader = uint(1)
	buyer  = uint(3)
	price  = int64(8000) // 80 元
)

// newStore 建一个 target 人团，leader 和 buyer 已参团。
// 库存 10 件，其中 4 件被别的订单预占；两人参团后 Available=4、Reserved=6。
func newStore(t *testing.T, target int) (*Store, []uint) {
	t.Helper()
	s := NewStore(map[uint]int64{leader: 100_000, buyer: 100_000}, Inventory{Available: 6, Reserved: 4},
		Group{ID: 1, PriceCents: price, TargetCount: target, Status: GroupOpen})
	var ids []uint
	for _, userID := range []uint{leader, buyer} {
		id, err := s.Join(1, userID)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return s, ids
}

func edit(t *testing.T, s *Store, fn func(tx *State)) {
	t.Helper()
	if err := s.Transaction(func(tx *State) error { fn(tx); return nil }); err != nil {
		t.Fatal(err)
	}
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

func assertInventory(t *testing.T, s *Store, available, reserved, sold int) {
	t.Helper()
	if got := s.InventorySnapshot(); got != (Inventory{available, reserved, sold}) {
		t.Fatalf("inventory = %+v, want available=%d reserved=%d sold=%d", got, available, reserved, sold)
	}
}

// assertDissolved 散团后的完整终态：两人各退一次，托管归零，别人的 4 件预占还在。
func assertDissolved(t *testing.T, s *Store, ids []uint, status string) {
	t.Helper()
	st := s.Snapshot()
	if st.Wallets[leader] != 100_000 || st.Wallets[buyer] != 100_000 {
		t.Fatalf("wallets = %v, 每人应正好退回 8000", st.Wallets)
	}
	if got := net(st, AccountGroupbuyEscrow); got != 0 {
		t.Fatalf("groupbuy_escrow = %d, want 0", got)
	}
	if len(st.Entries) != 8 {
		t.Fatalf("流水 %d 条, want 8", len(st.Entries))
	}
	if g := st.Groups[1]; g.Status != status || g.Members[0].Status != MemberRefunded || g.Members[1].Status != MemberRefunded {
		t.Fatalf("group = %+v, want %s", g, status)
	}
	for _, id := range ids {
		if st.Orders[id].Status != OrderClosed {
			t.Fatalf("order = %+v, want Closed", st.Orders[id])
		}
	}
	if !reflect.DeepEqual(st.Events, []uint{1}) {
		t.Fatalf("events = %v, want [1]", st.Events)
	}
	assertInventory(t, s, 6, 4, 0)
	assertBalanced(t, st)
}

func runTogether(n int, fn func(int) error) []error {
	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = fn(i)
		}(i)
	}
	close(start)
	wg.Wait()
	return errs
}

func TestExpireRefundsEveryMember(t *testing.T) {
	s, ids := newStore(t, 3)
	assertInventory(t, s, 4, 6, 0)
	if err := s.ExpireGroup(1); err != nil {
		t.Fatal(err)
	}
	assertDissolved(t, s, ids, GroupExpired)
	want := []Entry{
		{0, AccountGroupbuyEscrow, DirectionDebit, 8000, ids[0], 0, BizGroupBuyRefund},
		{leader, AccountUserWallet, DirectionCredit, 8000, ids[0], 100_000, BizGroupBuyRefund},
	}
	got := s.Snapshot().Entries[4:6]
	// 两条流水谁先写都可以。
	if !reflect.DeepEqual(got, want) && !reflect.DeepEqual(got, []Entry{want[1], want[0]}) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
}

func TestDissolveReportsWhoSwitched(t *testing.T) {
	s, ids := newStore(t, 3)
	if ok, err := s.Dissolve(1, GroupClosed); !ok || err != nil {
		t.Fatalf("第一次 ok=%v err=%v, want true/nil", ok, err)
	}
	if ok, err := s.Dissolve(1, GroupExpired); ok || err != nil {
		t.Fatalf("第二次 ok=%v err=%v, want false/nil", ok, err)
	}
	if err := s.ExpireGroup(1); err != nil {
		t.Fatalf("重复散团应静默跳过: %v", err)
	}
	if err := s.CloseGroup(1); !errors.Is(err, ErrGroupClosed) {
		t.Fatalf("重复关团 err = %v, want ErrGroupClosed", err)
	}
	assertDissolved(t, s, ids, GroupClosed)
	if ok, err := s.Dissolve(404, GroupExpired); ok || !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("ok=%v err=%v, want ErrGroupNotFound", ok, err)
	}
}

// 满员但还没成团的团仍是 open，运营可以关掉它。
func TestFullOpenGroupCanBeClosed(t *testing.T) {
	s, ids := newStore(t, 2)
	if err := s.CloseGroup(1); err != nil {
		t.Fatal(err)
	}
	assertDissolved(t, s, ids, GroupClosed)
}

func TestDissolveAfterSuccessDoesNothing(t *testing.T) {
	s, _ := newStore(t, 2)
	if ok, err := s.MarkGroupSuccess(1); !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	before := s.Snapshot()
	if ok, err := s.Dissolve(1, GroupExpired); ok || err != nil {
		t.Fatalf("ok=%v err=%v, want false/nil", ok, err)
	}
	if err := s.HandleExpiredEvent(1); err != nil {
		t.Fatal(err)
	}
	if after := s.Snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatalf("已成团的数据被改了: %+v", after)
	}
	assertInventory(t, s, 4, 4, 2)
}

// 退到第二个人才出错：第一个人的退款、关单、团状态、事件全部撤销，库存一件都不能放。
func TestRefundFailureRollsBackAndCanRetry(t *testing.T) {
	for _, tc := range []struct {
		name           string
		breakIt, fixIt func(tx *State)
		want           error
	}{
		{"第一条退款流水失败", func(tx *State) { tx.failAtEntry = 5 }, func(tx *State) { tx.failAtEntry = 0 }, ErrInjectedFailure},
		{"第二个人第一条流水失败", func(tx *State) { tx.failAtEntry = 7 }, func(tx *State) { tx.failAtEntry = 0 }, ErrInjectedFailure},
		{"第二个人第二条流水失败", func(tx *State) { tx.failAtEntry = 8 }, func(tx *State) { tx.failAtEntry = 0 }, ErrInjectedFailure},
		{"第二个人没有钱包", func(tx *State) { delete(tx.Wallets, buyer) }, func(tx *State) { tx.Wallets[buyer] = 92_000 }, ErrUserNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ids := newStore(t, 3)
			edit(t, s, tc.breakIt)
			before := s.Snapshot()
			if ok, err := s.Dissolve(1, GroupExpired); ok || !errors.Is(err, tc.want) {
				t.Fatalf("ok=%v err=%v, want false/%v", ok, err, tc.want)
			}
			if after := s.Snapshot(); !reflect.DeepEqual(before, after) {
				t.Fatalf("失败后数据变了\nbefore=%+v\nafter =%+v", before, after)
			}
			assertInventory(t, s, 4, 6, 0)

			edit(t, s, tc.fixIt)
			if err := s.ExpireGroup(1); err != nil {
				t.Fatal(err)
			}
			assertDissolved(t, s, ids, GroupExpired)
		})
	}
}

func TestExpiredEventReplayDoesNotRefundTwice(t *testing.T) {
	s, ids := newStore(t, 3)
	if err := s.ExpireGroup(1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := s.HandleExpiredEvent(1); err != nil {
			t.Fatalf("第 %d 次重投: %v", i+1, err)
		}
	}
	for i, err := range runTogether(64, func(int) error { return s.HandleExpiredEvent(1) }) {
		if err != nil {
			t.Fatalf("并发重投 %d: %v", i, err)
		}
	}
	assertDissolved(t, s, ids, GroupExpired)
}

// 事件只认已散团、已关团的团，不推进状态。
func TestExpiredEventIgnoresOtherGroups(t *testing.T) {
	s, _ := newStore(t, 3)
	before := s.Snapshot()
	for _, groupID := range []uint{1, 404} {
		if err := s.HandleExpiredEvent(groupID); err != nil {
			t.Fatalf("group %d: %v", groupID, err)
		}
	}
	if after := s.Snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatalf("open 的团被消费者改了: %+v", after)
	}
	assertInventory(t, s, 4, 6, 0)
}

// buyer 的订单已被别的路径关掉，那条路径放了预占但没退款：
// 散团跳过这张单，只放 1 件；随后事件把漏掉的退款补上。
func TestAlreadyClosedOrderIsSkippedThenRepaired(t *testing.T) {
	for _, status := range []string{GroupExpired, GroupClosed} {
		t.Run(status, func(t *testing.T) {
			s, ids := newStore(t, 3)
			edit(t, s, func(tx *State) {
				o := tx.Orders[ids[1]]
				o.Status = OrderClosed
				tx.Orders[o.ID] = o
			})
			s.ReleaseReservation()
			assertInventory(t, s, 5, 5, 0)

			if ok, err := s.Dissolve(1, status); !ok || err != nil {
				t.Fatalf("ok=%v err=%v, want true/nil", ok, err)
			}
			st := s.Snapshot()
			if st.Wallets[leader] != 100_000 || st.Wallets[buyer] != 92_000 || net(st, AccountGroupbuyEscrow) != price {
				t.Fatalf("wallets=%v escrow=%d, 散团只该退 leader", st.Wallets, net(st, AccountGroupbuyEscrow))
			}
			assertInventory(t, s, 6, 4, 0)

			for i := 0; i < 2; i++ {
				if err := s.HandleExpiredEvent(1); err != nil {
					t.Fatal(err)
				}
			}
			assertDissolved(t, s, ids, status)
		})
	}
}

func TestExpiredEventSkipsMissingOrder(t *testing.T) {
	s, ids := newStore(t, 3)
	edit(t, s, func(tx *State) { delete(tx.Orders, ids[0]) })
	if ok, err := s.Dissolve(1, GroupExpired); !ok || err != nil {
		t.Fatalf("ok=%v err=%v, want true/nil", ok, err)
	}
	if err := s.HandleExpiredEvent(1); err != nil {
		t.Fatal(err)
	}
	st := s.Snapshot()
	if st.Wallets[leader] != 92_000 || st.Wallets[buyer] != 100_000 {
		t.Fatalf("wallets = %v", st.Wallets)
	}
	assertInventory(t, s, 5, 5, 0)
}

func TestConcurrentExpireRefundsOnce(t *testing.T) {
	s, ids := newStore(t, 3)
	var switched atomic.Int32
	for i, err := range runTogether(64, func(int) error {
		ok, err := s.Dissolve(1, GroupExpired)
		if ok {
			switched.Add(1)
		}
		return err
	}) {
		if err != nil {
			t.Fatalf("第 %d 次散团: %v", i, err)
		}
	}
	if switched.Load() != 1 {
		t.Fatalf("switched = %d, want 1", switched.Load())
	}
	assertDissolved(t, s, ids, GroupExpired)
}

// 成团和散团同时到达：只有一个终态，另一方什么也不做。
func TestSuccessAndDissolveRaceHasOneOutcome(t *testing.T) {
	for round := 0; round < 20; round++ {
		s, ids := newStore(t, 2)
		var succeeded, dissolved atomic.Int32
		for i, err := range runTogether(64, func(i int) error {
			var ok bool
			var err error
			switch i % 3 {
			case 0:
				if ok, err = s.MarkGroupSuccess(1); ok {
					succeeded.Add(1)
				}
			case 1:
				if ok, err = s.Dissolve(1, GroupExpired); ok {
					dissolved.Add(1)
				}
			default:
				err = s.HandleExpiredEvent(1)
			}
			return err
		}) {
			if err != nil {
				t.Fatalf("round %d call %d: %v", round, i, err)
			}
		}
		if succeeded.Load()+dissolved.Load() != 1 {
			t.Fatalf("round %d: 成团 %d 次、散团 %d 次, 合计应为 1", round, succeeded.Load(), dissolved.Load())
		}
		if dissolved.Load() == 1 {
			assertDissolved(t, s, ids, GroupExpired)
			continue
		}
		st := s.Snapshot()
		if st.Groups[1].Status != GroupSuccess || net(st, AccountGroupbuyEscrow) != 0 ||
			net(st, AccountMerchantEscrow) != 16_000 || len(st.Events) != 0 {
			t.Fatalf("round %d: %+v", round, st)
		}
		assertInventory(t, s, 4, 4, 2)
		assertBalanced(t, st)
	}
}

func TestSnapshotReturnsCopy(t *testing.T) {
	s, _ := newStore(t, 3)
	first := s.Snapshot()
	first.Wallets[leader] = 0
	first.Groups[1].Members[0].UserID = 99
	second := s.Snapshot()
	if second.Wallets[leader] != 92_000 || second.Groups[1].Members[0].UserID != leader {
		t.Fatalf("Snapshot 泄漏了内部数据: %+v", second)
	}
}
