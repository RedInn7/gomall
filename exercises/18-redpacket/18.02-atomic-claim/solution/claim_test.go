//go:build exercise

package atomicclaim

import (
	"errors"
	"reflect"
	"sync"
	"testing"
)

const t0 int64 = 1732449600

var (
	errTimeout   = errors.New("lock wait timeout")
	errBadConn   = errors.New("driver: bad connection")
	errDuplicate = errors.New("duplicate claim")
)

// fakeDB 是内存领取表。fail 返回 (提交前报错, 提交后报错)。
type fakeDB struct {
	mu      sync.Mutex
	claims  map[uint]int64
	fail    func(userID uint) (before, after error)
	getErr  error
	txCalls int
}

// 并发测试重复多轮：只跑一轮时，“检查完先放锁”的写法常常碰巧通过。
const rounds = 200

func newFakeDB() *fakeDB { return &fakeDB{claims: make(map[uint]int64)} }

func (d *fakeDB) ClaimTx(userID uint, amount int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.txCalls++
	var before, after error
	if d.fail != nil {
		before, after = d.fail(userID)
	}
	if before != nil {
		return before
	}
	if _, ok := d.claims[userID]; ok {
		return errDuplicate
	}
	d.claims[userID] = amount
	return after
}

func (d *fakeDB) GetClaim(userID uint) (int64, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.getErr != nil {
		return 0, false, d.getErr
	}
	amount, ok := d.claims[userID]
	return amount, ok, nil
}

func (d *fakeDB) sum() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	var s int64
	for _, a := range d.claims {
		s += a
	}
	return s
}

func sum(xs []int64) int64 {
	var s int64
	for _, x := range xs {
		s += x
	}
	return s
}

func assertPool(t *testing.T, p *Pool, amounts []int64, claimed map[uint]string) {
	t.Helper()
	got := p.Snapshot()
	if len(got.Amounts) != len(amounts) || (len(amounts) > 0 && !reflect.DeepEqual(got.Amounts, amounts)) {
		t.Fatalf("amounts = %v, want %v", got.Amounts, amounts)
	}
	if len(got.Claimed) != len(claimed) || (len(claimed) > 0 && !reflect.DeepEqual(got.Claimed, claimed)) {
		t.Fatalf("claimed = %v, want %v", got.Claimed, claimed)
	}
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

func TestClaimPopsHeadAndWritesMark(t *testing.T) {
	p := NewPool([]int64{3000, 5000, 2000})
	got, err := p.Claim(101, t0)
	if err != nil || got != 3000 {
		t.Fatalf("got=%d err=%v, want 3000", got, err)
	}
	assertPool(t, p, []int64{5000, 2000}, map[uint]string{101: "3000:1732449600"})
}

func TestClaimErrorsAndPriority(t *testing.T) {
	p := NewPool([]int64{3000})
	if _, err := p.Claim(101, t0); err != nil {
		t.Fatal(err)
	}
	want := map[uint]string{101: "3000:1732449600"}
	// 份额已空：领过的人看到“已领过”，没领过的人看到“已抢完”
	if got, err := p.Claim(101, t0+5); got != 0 || !errors.Is(err, ErrRedPacketAlreadyTaken) {
		t.Fatalf("领过的人 got=%d err=%v, want ErrRedPacketAlreadyTaken", got, err)
	}
	if got, err := p.Claim(104, t0+5); got != 0 || !errors.Is(err, ErrRedPacketDrained) {
		t.Fatalf("没领过的人 got=%d err=%v, want ErrRedPacketDrained", got, err)
	}
	assertPool(t, p, nil, want)
}

func TestAlreadyTakenDoesNotPopAnotherShare(t *testing.T) {
	p := NewPool([]int64{3000, 5000})
	_, _ = p.Claim(101, t0)
	if _, err := p.Claim(101, t0+9); !errors.Is(err, ErrRedPacketAlreadyTaken) {
		t.Fatalf("err = %v, want ErrRedPacketAlreadyTaken", err)
	}
	assertPool(t, p, []int64{5000}, map[uint]string{101: "3000:1732449600"})
}

func TestRollbackRestoresShareAndMarkOnce(t *testing.T) {
	p := NewPool([]int64{3000, 5000, 2000})
	_, _ = p.Claim(101, t0)
	_, _ = p.Claim(102, t0)
	for i := 0; i < 3; i++ { // 重复回补只有第一次生效
		p.Rollback(101, 3000)
		assertPool(t, p, []int64{3000, 2000}, map[uint]string{102: "5000:1732449600"})
	}
	p.Rollback(999, 1) // 从没领过的人
	assertPool(t, p, []int64{3000, 2000}, map[uint]string{102: "5000:1732449600"})
	if got, err := p.Claim(101, t0+60); err != nil || got != 3000 {
		t.Fatalf("回补后重抢 got=%d err=%v", got, err)
	}
}

func TestServiceClaimSuccess(t *testing.T) {
	p, db := NewPool([]int64{3000, 5000}), newFakeDB()
	got, err := NewService(p, db).Claim(101, t0)
	if err != nil || got != 3000 || db.claims[101] != 3000 {
		t.Fatalf("got=%d err=%v claims=%v", got, err, db.claims)
	}
	assertPool(t, p, []int64{5000}, map[uint]string{101: "3000:1732449600"})
}

func TestServiceRejectedClaimNeverReachesDB(t *testing.T) {
	p, db := NewPool([]int64{3000}), newFakeDB()
	s := NewService(p, db)
	_, _ = s.Claim(101, t0)
	if _, err := s.Claim(101, t0); !errors.Is(err, ErrRedPacketAlreadyTaken) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Claim(102, t0); !errors.Is(err, ErrRedPacketDrained) {
		t.Fatalf("err = %v", err)
	}
	if db.txCalls != 1 {
		t.Fatalf("ClaimTx 被调用 %d 次, want 1", db.txCalls)
	}
}

// 工单 A：事务真的失败，份额和名单一起还原，用户能重抢。
func TestServiceRollsBackWhenNotCommitted(t *testing.T) {
	p, db := NewPool([]int64{3000, 5000}), newFakeDB()
	db.fail = func(uint) (error, error) { return errTimeout, nil }
	s := NewService(p, db)
	if got, err := s.Claim(101, t0); got != 0 || !errors.Is(err, errTimeout) {
		t.Fatalf("got=%d err=%v, want 原始错误", got, err)
	}
	assertPool(t, p, []int64{3000, 5000}, nil)
	db.fail = nil
	if got, err := s.Claim(101, t0+1); err != nil || got != 3000 {
		t.Fatalf("重抢 got=%d err=%v", got, err)
	}
}

// COMMIT 成功但回包丢了：按成功返回，份额不能放回。
func TestServiceCommitUnknownIsSuccess(t *testing.T) {
	p, db := NewPool([]int64{3000, 5000}), newFakeDB()
	db.fail = func(uint) (error, error) { return nil, errBadConn }
	got, err := NewService(p, db).Claim(101, t0)
	if err != nil || got != 3000 {
		t.Fatalf("got=%d err=%v, want 3000 nil", got, err)
	}
	assertPool(t, p, []int64{5000}, map[uint]string{101: "3000:1732449600"})
}

// 名单丢过一次，用户又弹出一份：唯一索引拦下，返回库里那笔的金额。
func TestServiceReturnsAmountStoredInDB(t *testing.T) {
	p, db := NewPool([]int64{5000}), newFakeDB()
	db.claims[101] = 3000
	got, err := NewService(p, db).Claim(101, t0)
	if err != nil || got != 3000 || db.claims[101] != 3000 {
		t.Fatalf("got=%d err=%v claims=%v, want 库里的 3000", got, err, db.claims)
	}
	assertPool(t, p, nil, map[uint]string{101: "5000:1732449600"})

	// “库里有记录”排在“红包已结束”前面
	p = NewPool([]int64{5000})
	db.fail = func(uint) (error, error) { return ErrRedPacketEnded, nil }
	if got, err := NewService(p, db).Claim(101, t0); err != nil || got != 3000 {
		t.Fatalf("got=%d err=%v, want 库里的 3000", got, err)
	}
}

func TestServiceKeepsMarkWhenItMustNotRollBack(t *testing.T) {
	for _, test := range []struct {
		name          string
		before, after error
		getErr        error
		want          error
	}{
		{"查库也失败，事务其实没提交", errTimeout, nil, errBadConn, errTimeout},
		{"查库也失败，事务其实已提交", nil, errTimeout, errBadConn, errTimeout},
		{"红包已结束", ErrRedPacketEnded, nil, nil, ErrRedPacketEnded},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, db := NewPool([]int64{3000, 5000}), newFakeDB()
			db.fail = func(uint) (error, error) { return test.before, test.after }
			db.getErr = test.getErr
			if got, err := NewService(p, db).Claim(101, t0); got != 0 || !errors.Is(err, test.want) {
				t.Fatalf("got=%d err=%v, want %v", got, err, test.want)
			}
			assertPool(t, p, []int64{5000}, map[uint]string{101: "3000:1732449600"})
		})
	}
}

func TestConcurrentUsersCompeteForShares(t *testing.T) {
	for range rounds {
		const shares = 10
		amounts := make([]int64, shares)
		for i := range amounts {
			amounts[i] = int64(i + 1)
		}
		p := NewPool(amounts)
		var mu sync.Mutex
		var won, total int64
		runTogether(64, func(i int) {
			got, err := p.Claim(uint(i+1), t0)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				won++
				total += got
			} else if !errors.Is(err, ErrRedPacketDrained) {
				t.Errorf("user %d: %v", i+1, err)
			}
		})
		if won != shares || total != 55 || len(p.Snapshot().Claimed) != shares {
			t.Fatalf("抢到 %d 人、共 %d 分、名单 %d 人", won, total, len(p.Snapshot().Claimed))
		}
	}
}

func TestConcurrentSameUserWinsOnce(t *testing.T) {
	for range rounds {
		amounts := make([]int64, 64)
		for i := range amounts {
			amounts[i] = 100
		}
		p := NewPool(amounts)
		var mu sync.Mutex
		won := 0
		runTogether(64, func(int) {
			if _, err := p.Claim(101, t0); err == nil {
				mu.Lock()
				won++
				mu.Unlock()
			} else if !errors.Is(err, ErrRedPacketAlreadyTaken) {
				t.Errorf("err = %v", err)
			}
		})
		if won != 1 || len(p.Snapshot().Amounts) != 63 {
			t.Fatalf("同一个人抢到 %d 次，剩 %d 份", won, len(p.Snapshot().Amounts))
		}
	}
}

func TestConcurrentRollbackReturnsOneShare(t *testing.T) {
	for range rounds {
		p := NewPool([]int64{3000})
		if _, err := p.Claim(101, t0); err != nil {
			t.Fatal(err)
		}
		runTogether(64, func(int) { p.Rollback(101, 3000) })
		assertPool(t, p, []int64{3000}, nil)
	}
}

// 一半人的事务失败、四分之一的人提交结果未知：库里的钱加池子里的钱始终等于总额。
func TestConcurrentServiceConservesMoney(t *testing.T) {
	for range rounds {
		amounts := make([]int64, 40)
		for i := range amounts {
			amounts[i] = int64(100 + i)
		}
		want := sum(amounts)
		p, db := NewPool(amounts), newFakeDB()
		db.fail = func(uid uint) (error, error) {
			switch uid % 4 {
			case 0, 1:
				return errTimeout, nil
			case 2:
				return nil, errBadConn
			}
			return nil, nil
		}
		s := NewService(p, db)
		runTogether(64, func(i int) { _, _ = s.Claim(uint(i+1), t0) })
		snap := p.Snapshot()
		if got := sum(snap.Amounts) + db.sum(); got != want {
			t.Fatalf("池子 %d + 已领 %d = %d, want %d", sum(snap.Amounts), db.sum(), got, want)
		}
		if len(db.claims) == 0 || len(snap.Claimed) != len(db.claims) {
			t.Fatalf("名单 %d 人，库里 %d 人", len(snap.Claimed), len(db.claims))
		}
	}
}

func TestSnapshotAndInputAreCopies(t *testing.T) {
	input := []int64{3000, 5000}
	p := NewPool(input)
	input[0] = 1
	_, _ = p.Claim(101, t0)
	snap := p.Snapshot()
	if len(snap.Amounts) != 1 || len(snap.Claimed) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	snap.Amounts[0] = 1
	snap.Claimed[101] = "9:9"
	assertPool(t, p, []int64{5000}, map[uint]string{101: "3000:1732449600"})
}
