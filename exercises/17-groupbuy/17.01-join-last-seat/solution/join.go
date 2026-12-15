//go:build exercise

package joinlastseat

import (
	"errors"
	"sync"
	"time"
)

// 返回给用户的业务错误，括号里是 gomall 的业务码。
var (
	ErrGroupNotFound = errors.New("group not found")           // 81005
	ErrGroupClosed   = errors.New("group already finished")    // 81004：已成团或已关团
	ErrGroupExpired  = errors.New("group expired")             // 81002
	ErrGroupFull     = errors.New("group is full")             // 81001
	ErrDuplicateJoin = errors.New("user already in the group") // 81003
)

// 数据层的原始结果，只在 JoinAtomic 和 Join 之间使用，不能直接返回给用户。
var (
	ErrNoRowsAffected  = errors.New("conditional update affected 0 rows")
	ErrUniqueViolation = errors.New("duplicate (group_id, user_id)")
)

// ErrMarkFailed 是 MarkGroupSuccess 的模拟故障。
var ErrMarkFailed = errors.New("injected mark-success failure")

type Status string

const (
	StatusOpen    Status = "open"    // 进行中，可加入
	StatusSuccess Status = "success" // 已成团
	StatusExpired Status = "expired" // 超时散团
	StatusClosed  Status = "closed"  // 人工关团
)

type Group struct {
	ID           uint
	TargetCount  int
	CurrentCount int
	Status       Status
	ExpireAt     time.Time
}

type Member struct {
	UserID  uint
	OrderID uint
}

type JoinResult struct {
	GroupID      uint
	OrderID      uint
	CurrentCount int // 本次加入后的人数
	TargetCount  int
	IsSuccess    bool // 本次加入后团是否已经成团
}

type Snapshot struct {
	Groups    map[uint]Group
	Members   map[uint][]Member
	MarkCalls int // MarkGroupSuccess 被调用的次数
}

// Store 用一把锁保护团表和成员表，模拟 MySQL 的行锁。
type Store struct {
	mu        sync.Mutex
	now       func() time.Time
	groups    map[uint]Group
	members   map[uint][]Member
	nextOrder uint
	markCalls int

	// 以下字段只给测试用，答题时不用管。
	afterLoad   func()
	beforeMark  func()
	failureMark bool
}

func NewStore(now func() time.Time) *Store {
	return &Store{
		now:       now,
		groups:    make(map[uint]Group),
		members:   make(map[uint][]Member),
		nextOrder: 100,
	}
}

// AddGroup 放入一个团和已有成员，CurrentCount 按成员数填写。
func (s *Store) AddGroup(g Group, userIDs ...uint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g.CurrentCount = len(userIDs)
	s.groups[g.ID] = g
	for _, userID := range userIDs {
		s.nextOrder++
		s.members[g.ID] = append(s.members[g.ID], Member{UserID: userID, OrderID: s.nextOrder})
	}
}

// load 普通读：返回这一刻的团副本，以及用户是否已在团里。
// 它自己加锁、返回前就放锁，所以调用方拿到结果时，团可能已经被别人改过。
func (s *Store) load(groupID, userID uint) (g Group, joined, found bool) {
	s.mu.Lock()
	g, found = s.groups[groupID]
	joined = s.hasMember(groupID, userID)
	s.mu.Unlock()
	if s.afterLoad != nil {
		s.afterLoad()
	}
	return g, joined, found
}

// hasMember 要求调用方已经持有 s.mu。
func (s *Store) hasMember(groupID, userID uint) bool {
	for _, m := range s.members[groupID] {
		if m.UserID == userID {
			return true
		}
	}
	return false
}

// MarkGroupSuccess 把满员且仍 open 的团推进到 success。
// 没抢到状态（没满，或已被别人推进、关闭）也返回 nil。它自己加锁，不能在持有 s.mu 时调用。
func (s *Store) MarkGroupSuccess(groupID uint) error {
	if s.beforeMark != nil {
		s.beforeMark()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markCalls++
	if s.failureMark {
		return ErrMarkFailed
	}
	g, ok := s.groups[groupID]
	if !ok || g.Status != StatusOpen || g.CurrentCount < g.TargetCount {
		return nil
	}
	g.Status = StatusSuccess
	s.groups[groupID] = g
	return nil
}

func (s *Store) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{
		Groups:    make(map[uint]Group, len(s.groups)),
		Members:   make(map[uint][]Member, len(s.members)),
		MarkCalls: s.markCalls,
	}
	for id, g := range s.groups {
		out.Groups[id] = g
	}
	for id, list := range s.members {
		out.Members[id] = append([]Member(nil), list...)
	}
	return out
}

// CheckBeforeJoin 抢名额之前的检查，只为尽早给出准确提示。可以参团时返回 nil。
func CheckBeforeJoin(g Group, joined bool, now time.Time) error {
	switch g.Status {
	case StatusSuccess, StatusClosed:
		return ErrGroupClosed
	case StatusExpired:
		return ErrGroupExpired
	}
	if !g.ExpireAt.After(now) {
		return ErrGroupExpired
	}
	if g.CurrentCount >= g.TargetCount {
		return ErrGroupFull
	}
	if joined {
		return ErrDuplicateJoin
	}
	return nil
}

// JoinAtomic 在一个临界区里完成“判断能不能进、人数加一、写成员”。
// 返回新订单号和加入后的人数。
func (s *Store) JoinAtomic(groupID, userID uint) (orderID uint, currentCount int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	g, ok := s.groups[groupID]
	if !ok || g.Status != StatusOpen || g.CurrentCount >= g.TargetCount || !g.ExpireAt.After(s.now()) {
		return 0, 0, ErrNoRowsAffected
	}
	if s.hasMember(groupID, userID) {
		return 0, 0, ErrUniqueViolation
	}

	g.CurrentCount++
	s.groups[groupID] = g
	s.nextOrder++
	s.members[groupID] = append(s.members[groupID], Member{UserID: userID, OrderID: s.nextOrder})
	return s.nextOrder, g.CurrentCount, nil
}

// ExplainJoinFailure 抢名额失败后，用重新读到的团解释失败原因。一定返回非 nil 的业务错误。
func ExplainJoinFailure(g Group, joined bool, now time.Time) error {
	if joined {
		return ErrDuplicateJoin
	}
	switch g.Status {
	case StatusSuccess, StatusClosed:
		return ErrGroupClosed
	case StatusExpired:
		return ErrGroupExpired
	}
	if !g.ExpireAt.After(now) {
		return ErrGroupExpired
	}
	return ErrGroupFull
}

// Join 参团的完整流程：预检、抢名额、失败解释、满员触发成团。
func (s *Store) Join(groupID, userID uint) (JoinResult, error) {
	g, joined, found := s.load(groupID, userID)
	if !found {
		return JoinResult{}, ErrGroupNotFound
	}
	if err := CheckBeforeJoin(g, joined, s.now()); err != nil {
		return JoinResult{}, err
	}

	orderID, count, err := s.JoinAtomic(groupID, userID)
	if err != nil {
		latest, joined, _ := s.load(groupID, userID)
		return JoinResult{}, ExplainJoinFailure(latest, joined, s.now())
	}

	result := JoinResult{GroupID: groupID, OrderID: orderID, CurrentCount: count, TargetCount: g.TargetCount}
	if count >= g.TargetCount {
		// 成团失败不影响这次参团：钱和名额都已经落定，留给定时任务补成团。
		if err := s.MarkGroupSuccess(groupID); err == nil {
			latest, _, _ := s.load(groupID, userID)
			result.IsSuccess = latest.Status == StatusSuccess
		}
	}
	return result, nil
}
