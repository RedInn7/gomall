//go:build exercise

package joinlastseat

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// clock 是可以在测试里拨动的时钟。
type clock struct{ nanos atomic.Int64 }

// 并发测试重复多轮：只跑一轮时，“检查完先放锁”的写法常常碰巧通过。
const rounds = 200

func newClock() *clock {
	c := &clock{}
	c.set(t0)
	return c
}
func (c *clock) set(t time.Time) { c.nanos.Store(t.UnixNano()) }
func (c *clock) now() time.Time  { return time.Unix(0, c.nanos.Load()).UTC() }

func openGroup(target int) Group {
	return Group{ID: 1, TargetCount: target, Status: StatusOpen, ExpireAt: t0.Add(time.Hour)}
}

// runTogether 让 n 个协程同时起跑，5 秒没跑完就判失败，避免死锁把测试挂住。
func runTogether(t *testing.T, n int, fn func(int)) {
	t.Helper()
	start, done := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			fn(i)
		}(i)
	}
	close(start)
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("5 秒内没有跑完，检查是否在持锁时又去加锁")
	}
}

// barrier 让前 n 次 load 都读完旧数据后再一起往下走，复现“都通过了预检”的竞争。
func barrier(n int) func() {
	var calls atomic.Int32
	release := make(chan struct{})
	return func() {
		k := calls.Add(1)
		if k == int32(n) {
			close(release)
		}
		if k <= int32(n) {
			select {
			case <-release:
			case <-time.After(2 * time.Second):
			}
		}
	}
}

// once 让动作只在第一次 load 之后发生。
func once(fn func()) func() {
	var o sync.Once
	return func() { o.Do(fn) }
}

func setStatus(s *Store, status Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.groups[1]
	g.Status = status
	s.groups[1] = g
}

func assertGroup(t *testing.T, s *Store, count int, status Status) Snapshot {
	t.Helper()
	snap := s.Snapshot()
	g := snap.Groups[1]
	if g.CurrentCount != count || g.Status != status {
		t.Fatalf("group = %+v, want count=%d status=%s", g, count, status)
	}
	if len(snap.Members[1]) != count {
		t.Fatalf("成员 %d 行，人数却是 %d", len(snap.Members[1]), count)
	}
	return snap
}

func TestJoinTakesOneSeat(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(3), 11)
	got, err := s.Join(1, 12)
	if err != nil {
		t.Fatal(err)
	}
	snap := assertGroup(t, s, 2, StatusOpen)
	member := snap.Members[1][1]
	if member.UserID != 12 || member.OrderID == 0 || member.OrderID == snap.Members[1][0].OrderID {
		t.Fatalf("member = %+v", member)
	}
	want := JoinResult{GroupID: 1, OrderID: member.OrderID, CurrentCount: 2, TargetCount: 3}
	if got != want {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
	if snap.MarkCalls != 0 {
		t.Fatalf("没满员就触发了成团，MarkCalls=%d", snap.MarkCalls)
	}
}

func TestCheckBeforeJoinOrder(t *testing.T) {
	future, past := t0.Add(time.Nanosecond), t0.Add(-time.Second)
	for _, tc := range []struct {
		name   string
		status Status
		expire time.Time
		count  int
		joined bool
		want   error
	}{
		{"可以参团", StatusOpen, future, 2, false, nil},
		{"已成团优先于过期、满员、重复", StatusSuccess, past, 3, true, ErrGroupClosed},
		{"已关团优先于过期、满员、重复", StatusClosed, past, 3, true, ErrGroupClosed},
		{"已散团优先于满员、重复", StatusExpired, future, 3, true, ErrGroupExpired},
		{"到期时间优先于满员、重复", StatusOpen, past, 3, true, ErrGroupExpired},
		{"正好到期也算过期", StatusOpen, t0, 2, false, ErrGroupExpired},
		{"满员优先于重复", StatusOpen, future, 3, true, ErrGroupFull},
		{"重复参团", StatusOpen, future, 2, true, ErrDuplicateJoin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := Group{ID: 1, TargetCount: 3, CurrentCount: tc.count, Status: tc.status, ExpireAt: tc.expire}
			if err := CheckBeforeJoin(g, tc.joined, t0); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestExplainJoinFailureOrder(t *testing.T) {
	future, past := t0.Add(time.Nanosecond), t0.Add(-time.Second)
	for _, tc := range []struct {
		name   string
		status Status
		expire time.Time
		count  int
		joined bool
		want   error
	}{
		{"重复优先于满员", StatusOpen, future, 3, true, ErrDuplicateJoin},
		{"重复优先于已成团", StatusSuccess, future, 3, true, ErrDuplicateJoin},
		{"重复优先于过期", StatusExpired, past, 2, true, ErrDuplicateJoin},
		{"已成团", StatusSuccess, past, 3, false, ErrGroupClosed},
		{"已关团", StatusClosed, past, 2, false, ErrGroupClosed},
		{"已散团", StatusExpired, future, 2, false, ErrGroupExpired},
		{"过期优先于满员", StatusOpen, past, 3, false, ErrGroupExpired},
		{"正好到期", StatusOpen, t0, 2, false, ErrGroupExpired},
		{"满员", StatusOpen, future, 3, false, ErrGroupFull},
		{"看不出原因时按满员返回", StatusOpen, future, 2, false, ErrGroupFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := Group{ID: 1, TargetCount: 3, CurrentCount: tc.count, Status: tc.status, ExpireAt: tc.expire}
			if err := ExplainJoinFailure(g, tc.joined, t0); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestJoinAtomicRejectsWithoutWriting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(*Group)
		groupID uint
		userID  uint
		want    error
	}{
		{"团不存在", func(*Group) {}, 9, 12, ErrNoRowsAffected},
		{"已成团", func(g *Group) { g.Status = StatusSuccess }, 1, 12, ErrNoRowsAffected},
		{"已散团", func(g *Group) { g.Status = StatusExpired }, 1, 12, ErrNoRowsAffected},
		{"已关团", func(g *Group) { g.Status = StatusClosed }, 1, 12, ErrNoRowsAffected},
		{"已满员", func(g *Group) { g.TargetCount = 1 }, 1, 12, ErrNoRowsAffected},
		{"正好到期", func(g *Group) { g.ExpireAt = t0 }, 1, 12, ErrNoRowsAffected},
		{"满员又重复时先看条件更新", func(g *Group) { g.TargetCount = 1 }, 1, 11, ErrNoRowsAffected},
		{"同一用户第二次", func(*Group) {}, 1, 11, ErrUniqueViolation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore(newClock().now)
			g := openGroup(3)
			tc.edit(&g)
			s.AddGroup(g, 11)
			if _, _, err := s.JoinAtomic(tc.groupID, tc.userID); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			snap := assertGroup(t, s, 1, g.Status)
			if len(snap.Groups) != 1 || len(snap.Members) != 1 {
				t.Fatalf("失败后多出了数据: %+v", snap)
			}
		})
	}
}

func TestJoinRejectsBeforeTakingSeat(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(3), 11)
	if got, err := s.Join(404, 12); !errors.Is(err, ErrGroupNotFound) || got != (JoinResult{}) {
		t.Fatalf("got=%+v err=%v, want ErrGroupNotFound", got, err)
	}
	if got, err := s.Join(1, 11); !errors.Is(err, ErrDuplicateJoin) || got != (JoinResult{}) {
		t.Fatalf("got=%+v err=%v, want ErrDuplicateJoin", got, err)
	}
	assertGroup(t, s, 1, StatusOpen)
}

// 成团之后成员再点一次：预检先看团状态，提示“已结束”，不是“重复参团”。
func TestMemberClicksAgainAfterSuccess(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(2), 11)
	if _, err := s.Join(1, 12); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(1, 12); !errors.Is(err, ErrGroupClosed) {
		t.Fatalf("err = %v, want ErrGroupClosed", err)
	}
	assertGroup(t, s, 2, StatusSuccess)
}

// 64 个人都看到还剩 1 个名额，只能进去 1 个。
func TestConcurrentLastSeatOnlyOneWins(t *testing.T) {
	for range rounds {
		const users = 64
		s := NewStore(newClock().now)
		s.AddGroup(openGroup(3), 11, 12)
		s.afterLoad = barrier(users)
		errs := make([]error, users)
		results := make([]JoinResult, users)
		runTogether(t, users, func(i int) { results[i], errs[i] = s.Join(1, uint(100+i)) })

		winners := 0
		for i, err := range errs {
			switch {
			case err == nil:
				winners++
				if !results[i].IsSuccess || results[i].CurrentCount != 3 {
					t.Fatalf("抢到最后名额的人 result = %+v", results[i])
				}
			case errors.Is(err, ErrGroupFull), errors.Is(err, ErrGroupClosed):
			default:
				t.Fatalf("user %d: err = %v", 100+i, err)
			}
		}
		if winners != 1 {
			t.Fatalf("%d 个人参团成功, want 1", winners)
		}
		if snap := assertGroup(t, s, 3, StatusSuccess); snap.MarkCalls != 1 {
			t.Fatalf("MarkCalls = %d, want 1", snap.MarkCalls)
		}
	}
}

// 同一个人在手机和浏览器同时点，团里还有很多空位：后到的撞唯一索引。
func TestSameUserTwoDevicesJoinsOnce(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(5), 11)
	assertOnlyOneJoin(t, s, 2, StatusOpen)
}

// 同一个人同时点，抢的正好是最后一个名额：后到的那次条件更新影响 0 行，仍要提示重复参团。
func TestSameUserLastSeatReturnsDuplicate(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(2), 11)
	assertOnlyOneJoin(t, s, 2, StatusSuccess)
}

func assertOnlyOneJoin(t *testing.T, s *Store, count int, status Status) {
	t.Helper()
	const clicks = 64
	s.afterLoad = barrier(clicks)
	errs := make([]error, clicks)
	runTogether(t, clicks, func(i int) { _, errs[i] = s.Join(1, 12) })
	ok := 0
	for i, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrDuplicateJoin) {
			t.Fatalf("第 %d 次点击 err = %v, want ErrDuplicateJoin", i, err)
		}
	}
	if ok != 1 {
		t.Fatalf("同一用户成功 %d 次, want 1", ok)
	}
	assertGroup(t, s, count, status)
}

// 预检通过之后、抢名额之前，团发生了变化：返回变化后的原因。
func TestFailureIsExplainedByLatestGroup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Store, *clock)
		want   error
	}{
		{"被人工关团", func(s *Store, _ *clock) { setStatus(s, StatusClosed) }, ErrGroupClosed},
		{"被超时散团", func(s *Store, _ *clock) { setStatus(s, StatusExpired) }, ErrGroupExpired},
		{"时间走到截止点", func(_ *Store, c *clock) { c.set(t0.Add(time.Hour)) }, ErrGroupExpired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClock()
			s := NewStore(c.now)
			s.AddGroup(openGroup(3), 11)
			s.afterLoad = once(func() { tc.change(s, c) })
			if got, err := s.Join(1, 12); !errors.Is(err, tc.want) || got != (JoinResult{}) {
				t.Fatalf("got=%+v err=%v, want %v", got, err, tc.want)
			}
			if n := s.Snapshot().Groups[1].CurrentCount; n != 1 {
				t.Fatalf("失败的参团改了人数: %d", n)
			}
		})
	}
}

// 10 人团进 9 个人，只有让人数达到目标的那一次触发成团。
func TestOnlyLastJoinerTriggersSuccess(t *testing.T) {
	for range rounds {
		s := NewStore(newClock().now)
		s.AddGroup(openGroup(10), 1)
		s.afterLoad = barrier(9)
		results := make([]JoinResult, 9)
		errs := make([]error, 9)
		runTogether(t, 9, func(i int) { results[i], errs[i] = s.Join(1, uint(100+i)) })
		seen := make(map[int]bool)
		for i, r := range results {
			if errs[i] != nil {
				t.Fatal(errs[i])
			}
			if seen[r.CurrentCount] {
				t.Fatalf("两个人拿到同一个人数 %d", r.CurrentCount)
			}
			seen[r.CurrentCount] = true
			if r.IsSuccess != (r.CurrentCount == 10) {
				t.Fatalf("result = %+v", r)
			}
		}
		if snap := assertGroup(t, s, 10, StatusSuccess); snap.MarkCalls != 1 {
			t.Fatalf("MarkCalls = %d, want 1", snap.MarkCalls)
		}
	}
}

// 成团那一步失败：参团照样成功，团停在“满员 + open”，等定时任务补成团。
func TestMarkFailureDoesNotFailJoin(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(2), 11)
	s.failureMark = true
	got, err := s.Join(1, 12)
	if err != nil || got.IsSuccess || got.OrderID == 0 || got.CurrentCount != 2 {
		t.Fatalf("got=%+v err=%v, 参团应成功且 IsSuccess=false", got, err)
	}
	assertGroup(t, s, 2, StatusOpen)
	if _, err := s.Join(1, 13); !errors.Is(err, ErrGroupFull) {
		t.Fatalf("err = %v, want ErrGroupFull", err)
	}

	s.failureMark = false
	if err := s.MarkGroupSuccess(1); err != nil {
		t.Fatal(err)
	}
	assertGroup(t, s, 2, StatusSuccess)
}

// 刚满员就被运营关团：MarkGroupSuccess 返回 nil，但不能告诉用户拼团成功。
func TestIsSuccessFollowsFinalStatus(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(2), 11)
	s.beforeMark = func() { setStatus(s, StatusClosed) }
	got, err := s.Join(1, 12)
	if err != nil || got.IsSuccess {
		t.Fatalf("got=%+v err=%v, want IsSuccess=false", got, err)
	}
	assertGroup(t, s, 2, StatusClosed)
}

func TestSnapshotReturnsCopy(t *testing.T) {
	s := NewStore(newClock().now)
	s.AddGroup(openGroup(3), 11)
	first := s.Snapshot()
	first.Groups[1] = Group{}
	first.Members[1][0].UserID = 99
	second := s.Snapshot()
	if second.Groups[1].TargetCount != 3 || second.Members[1][0].UserID != 11 {
		t.Fatalf("Snapshot 泄漏了内部数据: %+v", second)
	}
}
