//go:build exercise

package orphanrepair

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

const (
	t0     int64 = 1732449600 // 12:00:00
	expire       = t0 + 86400
)

var errTimeout = errors.New("lock wait timeout")

// 并发测试重复多轮：只跑一轮时，“检查完先放锁”的写法常常碰巧通过。
const rounds = 200

func newService(amounts ...int64) *Service {
	return &Service{Cache: NewCache(amounts), Store: NewStore(sum(amounts), len(amounts), expire)}
}

func sum(xs []int64) int64 {
	var s int64
	for _, x := range xs {
		s += x
	}
	return s
}

// grab 只走 Redis 这一步，不落库，相当于抢到之后进程卡住或断电。
func grab(t *testing.T, s *Service, uid uint, now int64) int64 {
	t.Helper()
	amount, err := s.Cache.Claim(uid, now)
	if err != nil {
		t.Fatalf("user %d: %v", uid, err)
	}
	return amount
}

// pay 抢到并正常落库。
func pay(t *testing.T, s *Service, uid uint, now int64) {
	t.Helper()
	if err := s.Store.ClaimTx(uid, grab(t, s, uid, now)); err != nil {
		t.Fatalf("user %d: %v", uid, err)
	}
}

// assertMoney 检查资金守恒：托管 + 已领 + 已退 = 总额，且都不为负。
func assertMoney(t *testing.T, s *Service) StoreSnapshot {
	t.Helper()
	got := s.Store.Snapshot()
	var claimed int64
	for _, a := range got.Claims {
		claimed += a
	}
	if got.Escrow < 0 || got.Refunded < 0 || got.Escrow+claimed+got.Refunded != s.Store.total {
		t.Fatalf("托管 %d + 已领 %d + 已退 %d != 总额 %d", got.Escrow, claimed, got.Refunded, s.Store.total)
	}
	return got
}

func runTogether(n int, fn func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

func TestRollbackRespectsMark(t *testing.T) {
	c := NewCache([]int64{3000, 5000, 2000})
	_, _ = c.Claim(101, t0)
	_, _ = c.Claim(102, t0)
	for i := 0; i < 2; i++ { // 第二次是重复回补
		if err := c.Rollback(101, 3000); err != nil {
			t.Fatal(err)
		}
		want := CacheSnapshot{[]int64{3000, 2000}, map[uint]string{102: "5000:1732449600"}}
		if got := c.Snapshot(); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	if !c.LockForRepair(102, "5000:1732449600") {
		t.Fatal("名单项没变，应该能抢占")
	}
	if err := c.Rollback(102, 5000); !errors.Is(err, ErrClaimRepairing) {
		t.Fatalf("err = %v, want ErrClaimRepairing", err)
	}
	want := CacheSnapshot{[]int64{3000, 2000}, map[uint]string{102: "5000:1732449600:r"}}
	if got := c.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("对账已接手，什么都不能改：got %+v, want %+v", got, want)
	}
}

func TestLockForRepairComparesRawValue(t *testing.T) {
	c := NewCache([]int64{3000})
	_, _ = c.Claim(101, t0)
	old := "3000:1732449600"
	if c.LockForRepair(999, "") {
		t.Fatal("名单上没有的人不能抢占")
	}
	_ = c.Rollback(101, 3000)
	if c.LockForRepair(101, old) {
		t.Fatal("名单项已被回补擦掉，不能抢占")
	}
	_, _ = c.Claim(101, t0+90) // 回补后又抢了一次
	if c.LockForRepair(101, old) {
		t.Fatal("名单项换成了新的一次领取，不能拿旧值抢占")
	}
	for _, raw := range []string{"3000:1732449690", "3000:1732449690:r"} {
		if !c.LockForRepair(101, raw) {
			t.Fatalf("raw=%s 应该抢占成功", raw)
		}
		if got := c.Snapshot().Claimed[101]; got != "3000:1732449690:r" {
			t.Fatalf("名单项 = %q，:r 只能有一个", got)
		}
	}
}

// 讲义算例：12:00:00 抢到后断电，12:00:40 不动，满 60 秒才补。
func TestReconcileHonorsGraceWindow(t *testing.T) {
	s := newService(3000, 5000, 2000)
	grab(t, s, 101, t0)
	for _, now := range []int64{t0 + 40, t0 + 59} {
		if got := s.Reconcile(now); got != (ReconcileResult{Pending: true}) {
			t.Fatalf("now=t0+%d: %+v, want 只有 Pending", now-t0, got)
		}
		if raw := s.Cache.Snapshot().Claimed[101]; raw != "3000:1732449600" {
			t.Fatalf("在途名单项被改成 %q", raw)
		}
		if len(s.Store.Snapshot().Claims) != 0 {
			t.Fatal("在途领取被提前补发")
		}
	}
	if got := s.Reconcile(t0 + 60); got != (ReconcileResult{Repaired: 1}) {
		t.Fatalf("满 60 秒: %+v, want Repaired=1", got)
	}
	if raw := s.Cache.Snapshot().Claimed[101]; raw != "3000:1732449600:r" {
		t.Fatalf("名单项 = %q, want 末尾加 :r", raw)
	}
	for i := 0; i < 3; i++ { // 重复运行不多发
		if got := s.Reconcile(t0 + 200); got != (ReconcileResult{}) {
			t.Fatalf("重复对账 %+v, want 空结果", got)
		}
	}
	if got := assertMoney(t, s); got.Claims[101] != 3000 || got.Escrow != 7000 || got.Remaining != 2 {
		t.Fatalf("store = %+v", got)
	}
}

// 已落库的名单项不是孤儿：不加 :r，也不再发事务。
func TestReconcileChecksDBBeforeLock(t *testing.T) {
	s := newService(3000, 5000)
	pay(t, s, 101, t0)
	s.Store.onClaimTx = func(uid uint) error {
		t.Errorf("用户 %d 已落库，不该再调 ClaimTx", uid)
		return nil
	}
	if got := s.Reconcile(t0 + 600); got != (ReconcileResult{}) {
		t.Fatalf("got %+v", got)
	}
	if raw := s.Cache.Snapshot().Claimed[101]; raw != "3000:1732449600" {
		t.Fatalf("已落库的名单项被改成 %q", raw)
	}
}

func TestReconcileRetriesAfterFailure(t *testing.T) {
	s := newService(3000, 5000)
	grab(t, s, 101, t0)
	s.Store.onClaimTx = func(uint) error { return errTimeout }
	if got := s.Reconcile(t0 + 120); got != (ReconcileResult{Pending: true}) {
		t.Fatalf("补发失败 %+v, want Pending", got)
	}
	if raw := s.Cache.Snapshot().Claimed[101]; raw != "3000:1732449600:r" {
		t.Fatalf("补发失败后名单项 = %q, :r 要留着", raw)
	}
	s.Store.onClaimTx = nil
	if got := s.Reconcile(t0 + 240); got != (ReconcileResult{Repaired: 1}) {
		t.Fatalf("下一轮 %+v, want Repaired=1", got)
	}
	assertMoney(t, s)
}

// 对账列完名单之后，原请求抢先回补：这一份已回到池子，不能再补发。
func TestReconcileSkipsShareRolledBackMeanwhile(t *testing.T) {
	s := newService(3000, 3000)
	grab(t, s, 101, t0)
	grab(t, s, 102, t0)
	s.Store.onClaimTx = func(uid uint) error { // 正在补其中一个人时，另一个人的请求醒来回补
		other := 101 + 102 - uid
		if err := s.Cache.Rollback(other, 3000); err != nil {
			t.Errorf("rollback: %v", err)
		}
		return nil
	}
	if got := s.Reconcile(t0 + 120); got != (ReconcileResult{Repaired: 1, Pending: true}) {
		t.Fatalf("got %+v, want 只补一份，另一份本轮不下结论", got)
	}
	got := assertMoney(t, s)
	if len(got.Claims) != 1 || len(s.Cache.Snapshot().Amounts) != 1 {
		t.Fatalf("已领 %v，池子 %v：同一份既补发又回到池子", got.Claims, s.Cache.Snapshot().Amounts)
	}
}

// 补发时原请求刚好提交：不算补发，也不算没下结论。
func TestReconcileTreatsDuplicateAsDone(t *testing.T) {
	s := newService(3000, 5000)
	grab(t, s, 101, t0)
	s.Store.onClaimTx = func(uint) error {
		s.Store.onClaimTx = nil
		return s.Store.ClaimTx(101, 3000)
	}
	if got := s.Reconcile(t0 + 120); got != (ReconcileResult{}) {
		t.Fatalf("got %+v, want 空结果", got)
	}
	if got := assertMoney(t, s); got.Claims[101] != 3000 {
		t.Fatalf("store = %+v", got)
	}
}

func TestReconcileIgnoresEndedPacket(t *testing.T) {
	s := newService(3000, 5000)
	grab(t, s, 101, t0)
	s.Store.status = StatusRefunded
	if got := s.Reconcile(t0 + 120); got != (ReconcileResult{}) {
		t.Fatalf("got %+v", got)
	}
	if raw := s.Cache.Snapshot().Claimed[101]; raw != "3000:1732449600" {
		t.Fatalf("名单项被改成 %q", raw)
	}

	// 对账途中红包被退款：停下来，不算 Pending
	s = newService(3000, 5000)
	grab(t, s, 101, t0)
	s.Store.onClaimTx = func(uint) error { return ErrEnded }
	if got := s.Reconcile(t0 + 120); got != (ReconcileResult{}) {
		t.Fatalf("途中结束 got %+v", got)
	}
}

func TestCompensate(t *testing.T) {
	mark := "3000:1732449600"
	for _, test := range []struct {
		name    string
		prepare func(s *Service)
		txErr   error
		want    int64
		wantErr error
		mark    string
		shares  int
	}{
		{"没落库，普通回补", func(*Service) {}, errTimeout, 0, errTimeout, "", 2},
		{"其实已落库", func(s *Service) { _ = s.Store.ClaimTx(101, 3000) }, errTimeout, 3000, nil, mark, 1},
		{"红包已结束，不放回", func(s *Service) { s.Store.status = StatusRefunded }, ErrEnded, 0, ErrEnded, mark, 1},
		{"对账接手且已补上", func(s *Service) { s.Reconcile(t0 + 90) }, errTimeout, 3000, nil, mark + ":r", 1},
		{"对账接手但还没补上", func(s *Service) { s.Cache.LockForRepair(101, mark) }, errTimeout, 0, errTimeout, mark + ":r", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newService(3000, 5000)
			grab(t, s, 101, t0)
			test.prepare(s)
			got, err := s.Compensate(101, 3000, test.txErr)
			if got != test.want || !errors.Is(err, test.wantErr) {
				t.Fatalf("got=%d err=%v, want %d %v", got, err, test.want, test.wantErr)
			}
			snap := s.Cache.Snapshot()
			if snap.Claimed[101] != test.mark || len(snap.Amounts) != test.shares {
				t.Fatalf("cache = %+v, want 名单 %q、剩 %d 份", snap, test.mark, test.shares)
			}
			assertMoney(t, s)
		})
	}
}

// 第一次查库还没有，回补之前对账把钱补上了：看到 :r 后要再查一次库。
func TestCompensateAsksDBAgainWhenRepairing(t *testing.T) {
	s := newService(3000, 5000)
	grab(t, s, 101, t0)
	s.Store.onGetClaim = func(uint) {
		s.Store.onGetClaim = nil
		s.Reconcile(t0 + 90)
	}
	got, err := s.Compensate(101, 3000, errTimeout)
	if err != nil || got != 3000 {
		t.Fatalf("got=%d err=%v, want 3000 nil", got, err)
	}
	if n := len(s.Cache.Snapshot().Amounts); n != 1 {
		t.Fatalf("池子剩 %d 份, want 1", n)
	}
}

// 讲义算例：A、B 各领 30 元，C 的 20 元是孤儿，没人领的是 20 元。
func TestExpireRepairsBeforeRefund(t *testing.T) {
	s := newService(3000, 3000, 2000, 2000)
	pay(t, s, 1, t0)
	pay(t, s, 2, t0)
	grab(t, s, 3, t0)
	if got, err := s.Expire(expire - 1); got != 0 || !errors.Is(err, ErrNotExpired) {
		t.Fatalf("没到期 got=%d err=%v", got, err)
	}
	if got, err := s.Expire(expire); err != nil || got != 2000 {
		t.Fatalf("到期 got=%d err=%v, want 退 2000", got, err)
	}
	for i := 0; i < 3; i++ {
		if got, err := s.Expire(expire + 9999); err != nil || got != 0 {
			t.Fatalf("重复退款 got=%d err=%v, want 0 nil", got, err)
		}
	}
	got := assertMoney(t, s)
	if got.Status != StatusRefunded || got.Escrow != 0 || got.Refunded != 2000 || got.Claims[3] != 2000 {
		t.Fatalf("store = %+v", got)
	}
	if n := len(s.Cache.Snapshot().Amounts); n != 0 {
		t.Fatalf("退款后池子还剩 %d 份", n)
	}
}

func TestExpireHoldsForPendingThenRefunds(t *testing.T) {
	s := newService(3000, 5000)
	grab(t, s, 101, expire-10) // 过期前 10 秒抢到，到期时还在途
	s.Store.onClaimTx = func(uint) error { return errTimeout }
	for _, now := range []int64{expire, expire + 60, expire + RefundHold - 1} {
		if got, err := s.Expire(now); got != 0 || !errors.Is(err, ErrRefundHeld) {
			t.Fatalf("now=expire+%d got=%d err=%v, want ErrRefundHeld", now-expire, got, err)
		}
		if st := assertMoney(t, s); st.Status != StatusActive || st.Refunded != 0 {
			t.Fatalf("等待期间 store = %+v", st)
		}
	}
	if got, err := s.Expire(expire + RefundHold); err != nil || got != 8000 {
		t.Fatalf("等满 1 小时 got=%d err=%v, want 全退 8000", got, err)
	}
	s.Store.onClaimTx = nil
	if err := s.Store.ClaimTx(101, 3000); !errors.Is(err, ErrEnded) {
		t.Fatalf("退款后领取 err=%v", err)
	}
	if got := assertMoney(t, s); got.Escrow != 0 {
		t.Fatalf("store = %+v", got)
	}
}

// 过期回收列完名单后，另一个对账任务抢占了其中一份、还没补完：这时不能退款。
func TestExpireWaitsForShareHeldByOtherTask(t *testing.T) {
	s := newService(3000, 3000, 4000)
	grab(t, s, 101, t0)
	grab(t, s, 102, t0)
	var held uint
	s.Store.onClaimTx = func(uid uint) error { // 正在补其中一个人时，另一个人的那份被别的任务抢占
		s.Store.onClaimTx = nil
		held = 101 + 102 - uid
		if !s.Cache.LockForRepair(held, "3000:1732449600") {
			t.Error("另一个任务应该抢占成功")
		}
		return nil
	}
	if got, err := s.Expire(expire); got != 0 || !errors.Is(err, ErrRefundHeld) {
		t.Fatalf("got=%d err=%v, want ErrRefundHeld", got, err)
	}
	if err := s.Store.ClaimTx(held, 3000); err != nil {
		t.Fatalf("另一个任务补发失败：%v", err)
	}
	if got, err := s.Expire(expire + 300); err != nil || got != 4000 {
		t.Fatalf("下一轮 got=%d err=%v, want 退 4000", got, err)
	}
	if got := assertMoney(t, s); len(got.Claims) != 2 || got.Escrow != 0 {
		t.Fatalf("store = %+v", got)
	}
}

func TestExpireWhenLastShareIsOrphan(t *testing.T) {
	s := newService(3000)
	grab(t, s, 101, t0)
	if got, err := s.Expire(expire); err != nil || got != 0 {
		t.Fatalf("got=%d err=%v, want 0 nil", got, err)
	}
	if got := assertMoney(t, s); got.Status != StatusFinished || got.Claims[101] != 3000 {
		t.Fatalf("store = %+v, want finished", got)
	}
}

// Redis 的份额全丢了，退款金额仍然按数据库算。
func TestRefundDoesNotTrustCache(t *testing.T) {
	s := newService(3000, 5000, 2000)
	pay(t, s, 101, t0)
	s.Cache.ReleaseLeft()
	if got, err := s.Expire(expire); err != nil || got != 7000 {
		t.Fatalf("got=%d err=%v, want 7000", got, err)
	}
	if got := s.Store.RefundLeft(); got != 0 {
		t.Fatalf("重复退款 %d", got)
	}
	assertMoney(t, s)
}

func TestConcurrentReconcilePaysOnce(t *testing.T) {
	amounts := make([]int64, 32)
	for i := range amounts {
		amounts[i] = int64(100 + i)
	}
	s := newService(amounts...)
	for uid := uint(1); uid <= 20; uid++ {
		grab(t, s, uid, t0)
	}
	var mu sync.Mutex
	repaired := 0
	runTogether(64, func(int) {
		r := s.Reconcile(t0 + 120)
		mu.Lock()
		repaired += r.Repaired
		mu.Unlock()
	})
	if got := assertMoney(t, s); repaired != 20 || len(got.Claims) != 20 || got.Remaining != 12 {
		t.Fatalf("补发 %d 次，库里 %d 人，剩 %d 份", repaired, len(got.Claims), got.Remaining)
	}
}

// 32 个慢请求醒来回补，同时 32 个协程在对账：每一份要么在池子里，要么在库里，不会两边都有。
func TestConcurrentRollbackAndRepairAreExclusive(t *testing.T) {
	for round := 0; round < 50; round++ {
		amounts := make([]int64, 40)
		for i := range amounts {
			amounts[i] = int64(100 + i)
		}
		s := newService(amounts...)
		got := make([]int64, 33)
		for uid := 1; uid <= 32; uid++ {
			got[uid] = grab(t, s, uint(uid), t0)
		}
		runTogether(64, func(i int) {
			if i%2 == 0 {
				s.Reconcile(t0 + 120)
				return
			}
			uid := i/2 + 1
			_, _ = s.Compensate(uint(uid), got[uid], errTimeout)
		})
		st := assertMoney(t, s)
		if pool := sum(s.Cache.Snapshot().Amounts); pool != st.Escrow {
			t.Fatalf("池子 %d 分，托管 %d 分：有一份被处理了两次", pool, st.Escrow)
		}
	}
}

func TestConcurrentExpireRefundsOnce(t *testing.T) {
	for range rounds {
		s := newService(3000, 3000, 2000, 2000)
		pay(t, s, 1, t0)
		grab(t, s, 2, t0)
		s.Reconcile(expire) // 孤儿先由对账任务补好，这里只比谁来退款
		var mu sync.Mutex
		var refunded int64
		runTogether(64, func(int) {
			left, err := s.Expire(expire)
			if err != nil {
				t.Errorf("err = %v", err)
			}
			mu.Lock()
			refunded += left
			mu.Unlock()
		})
		got := assertMoney(t, s)
		if refunded != 4000 || got.Refunded != 4000 || got.Escrow != 0 || got.Claims[2] != 3000 {
			t.Fatalf("返回合计 %d，store = %+v", refunded, got)
		}
	}
}

func TestSnapshotsAreCopies(t *testing.T) {
	s := newService(3000, 5000)
	pay(t, s, 101, t0)
	cs, ss := s.Cache.Snapshot(), s.Store.Snapshot()
	cs.Amounts[0], cs.Claimed[101], ss.Claims[101] = 1, "9:9", 1
	if c := s.Cache.Snapshot(); c.Amounts[0] != 5000 || c.Claimed[101] != "3000:1732449600" {
		t.Fatalf("cache = %+v", c)
	}
	if s.Store.Snapshot().Claims[101] != 3000 {
		t.Fatal("store 的内部数据被改了")
	}
}
