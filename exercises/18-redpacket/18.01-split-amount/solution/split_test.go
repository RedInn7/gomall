//go:build exercise

package splitamount

import (
	"errors"
	"math"
	"math/rand"
	"reflect"
	"testing"
)

// scriptRand 按剧本出数，并记下每次 Int63n 收到的上限。
type scriptRand struct {
	draws    []int64 // 依次返回的值；-1 表示返回允许的最大值 n-1；用完后一律返回 0
	bounds   []int64 // 每次 Int63n(n) 收到的 n
	shuffles []int   // 每次 Shuffle(n) 收到的 n
	reverse  bool    // true 时 Shuffle 把顺序整个倒过来
}

func (r *scriptRand) Int63n(n int64) int64 {
	r.bounds = append(r.bounds, n)
	if n <= 0 {
		return 0
	}
	var v int64
	if k := len(r.bounds) - 1; k < len(r.draws) {
		v = r.draws[k]
	}
	if v < 0 || v >= n {
		v = n - 1
	}
	return v
}

func (r *scriptRand) Shuffle(n int, swap func(i, j int)) {
	r.shuffles = append(r.shuffles, n)
	if r.reverse {
		for i, j := 0, n-1; i < j; i, j = i+1, j-1 {
			swap(i, j)
		}
	}
}

func sum(xs []int64) int64 {
	var s int64
	for _, x := range xs {
		s += x
	}
	return s
}

// 讲义里的算例：1000 分拆 3 份，依次抽中 300、500，最后一份拿走 200。
func TestLectureExample(t *testing.T) {
	rng := &scriptRand{draws: []int64{299, 499}}
	got, err := SplitRedPacket(1000, 3, rng)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{300, 500, 200}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shares = %v, want %v", got, want)
	}
	if want := []int64{665, 699}; !reflect.DeepEqual(rng.bounds, want) {
		t.Fatalf("每次抽取的上限 = %v, want %v", rng.bounds, want)
	}
}

func TestInvalidInputDoesNotTouchRand(t *testing.T) {
	for _, test := range []struct {
		name  string
		total int64
		count int
	}{
		{"份数为 0", 100, 0},
		{"份数为负", 100, -1},
		{"总额为 0", 0, 1},
		{"总额为负", -5, 1},
		{"差 1 分不够每份 1 分", 9, 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			rng := &scriptRand{}
			got, err := SplitRedPacket(test.total, test.count, rng)
			if !errors.Is(err, ErrRedPacketSplitInvalid) {
				t.Fatalf("error = %v, want ErrRedPacketSplitInvalid", err)
			}
			if got != nil || len(rng.bounds) != 0 || len(rng.shuffles) != 0 {
				t.Fatalf("shares=%v bounds=%v shuffles=%v，非法输入不该有任何动作", got, rng.bounds, rng.shuffles)
			}
		})
	}
}

func TestBoundaryShares(t *testing.T) {
	for _, test := range []struct {
		name   string
		total  int64
		count  int
		draws  []int64
		want   []int64
		bounds []int64
	}{
		{"只有一份，不抽直接拿走", 888, 1, nil, []int64{888}, nil},
		{"总额等于份数，每份 1 分", 4, 4, []int64{-1, -1, -1}, []int64{1, 1, 1, 1}, []int64{1, 1, 1}},
		{"只多出 1 分", 5, 4, []int64{-1, -1, -1}, []int64{1, 1, 1, 2}, []int64{1, 1, 1}},
		{"先除后乘", 5, 3, []int64{-1, -1}, []int64{1, 3, 1}, []int64{1, 3}},
		{"每次都抽到上限", 1000, 3, []int64{-1, -1}, []int64{665, 333, 2}, []int64{665, 333}},
		{"每次都抽到 1 分", 1000, 3, []int64{0, 0}, []int64{1, 1, 998}, []int64{665, 997}},
	} {
		t.Run(test.name, func(t *testing.T) {
			rng := &scriptRand{draws: test.draws}
			got, err := SplitRedPacket(test.total, test.count, rng)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) || !reflect.DeepEqual(rng.bounds, test.bounds) {
				t.Fatalf("shares=%v bounds=%v, want %v %v", got, rng.bounds, test.want, test.bounds)
			}
		})
	}
}

func TestHugeTotalDoesNotOverflow(t *testing.T) {
	rng := &scriptRand{draws: []int64{-1}}
	got, err := SplitRedPacket(math.MaxInt64, 3, rng)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || len(rng.bounds) == 0 || rng.bounds[0] != int64(math.MaxInt64)/3*2-1 {
		t.Fatalf("shares=%v bounds=%v，上限算溢出了", got, rng.bounds)
	}
	rest := int64(math.MaxInt64)
	for i, a := range got {
		if a < 1 || a > rest {
			t.Fatalf("第 %d 份 = %d", i, a)
		}
		rest -= a
	}
	if rest != 0 {
		t.Fatalf("总和差了 %d 分", rest)
	}
}

func TestShuffleIsAppliedOnce(t *testing.T) {
	rng := &scriptRand{draws: []int64{299, 499}, reverse: true}
	got, err := SplitRedPacket(1000, 3, rng)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rng.shuffles, []int{3}) {
		t.Fatalf("Shuffle 调用 = %v, want 一次 Shuffle(3)", rng.shuffles)
	}
	if want := []int64{200, 500, 300}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shares = %v, want %v（打乱结果要写回返回值）", got, want)
	}
}

// 大量随机输入：总和精确、每份至少 1 分、每次上限都等于公式算出来的数。
func TestRandomInputsKeepInvariants(t *testing.T) {
	input := rand.New(rand.NewSource(18))
	for round := 0; round < 2000; round++ {
		count := input.Intn(50) + 1
		total := int64(count) + input.Int63n(20001)
		rng := &scriptRand{}
		for i := 0; i < count-1; i++ {
			rng.draws = append(rng.draws, input.Int63n(400))
		}
		got, err := SplitRedPacket(total, count, rng)
		if err != nil || len(got) != count || sum(got) != total {
			t.Fatalf("total=%d count=%d: shares=%v sum=%d err=%v", total, count, got, sum(got), err)
		}
		if len(rng.bounds) != count-1 {
			t.Fatalf("total=%d count=%d: 抽了 %d 次，want %d", total, count, len(rng.bounds), count-1)
		}
		remain := total
		for i, a := range got { // 剧本里的 Shuffle 不换位置，顺序就是抽取顺序
			if a < 1 {
				t.Fatalf("total=%d count=%d: 第 %d 份 = %d", total, count, i, a)
			}
			if i < count-1 {
				left := int64(count - i)
				if want := min(remain/left*2-1, remain-(left-1)); rng.bounds[i] != want {
					t.Fatalf("remain=%d left=%d: 上限 = %d, want %d", remain, left, rng.bounds[i], want)
				}
			}
			remain -= a
		}
	}
}

func TestSameSeedSameResult(t *testing.T) {
	first, err := SplitRedPacket(20000, 100, rand.New(rand.NewSource(7)))
	if err != nil || len(first) != 100 || sum(first) != 20000 {
		t.Fatalf("shares=%v err=%v", first, err)
	}
	second, _ := SplitRedPacket(20000, 100, rand.New(rand.NewSource(7)))
	if !reflect.DeepEqual(first, second) {
		t.Fatal("同一个种子拆出了两种结果，说明用了参数以外的随机源")
	}
	other, _ := SplitRedPacket(20000, 100, rand.New(rand.NewSource(8)))
	if reflect.DeepEqual(first, other) {
		t.Fatal("换了种子结果却一样，说明没有用传进来的随机源")
	}
}
