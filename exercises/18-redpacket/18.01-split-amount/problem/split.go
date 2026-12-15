//go:build exercise

package splitamount

import "errors"

var ErrRedPacketSplitInvalid = errors.New("红包金额或份数非法")

// Rand 是拆包用到的随机源。*math/rand.Rand 已经满足这个接口，
// 测试会换成按剧本出数的实现，所以函数里不要自己创建随机源。
type Rand interface {
	// Int63n 返回 [0, n) 内的随机整数，n 必须大于 0。
	Int63n(n int64) int64
	// Shuffle 打乱 n 个元素，swap 负责交换第 i 个和第 j 个。
	Shuffle(n int, swap func(i, j int))
}

// SplitRedPacket 用二倍均值法把 total 分拆成 count 份。
func SplitRedPacket(total int64, count int, rng Rand) ([]int64, error) {
	// TODO 1：count <= 0 或 total < count 时返回 nil 和 ErrRedPacketSplitInvalid，此时不要动用 rng。
	// TODO 2：前 count-1 份逐份抽取。剩余 remain 分、还剩 left 份（含当前这份）时，
	//         上限 hi = remain/left*2 - 1，先做整数除法再乘 2。
	// TODO 3：hi 不能超过 remain-(left-1)，给后面每份留够 1 分。
	// TODO 4：当前这份 = rng.Int63n(hi) + 1，每份只调用一次 Int63n，然后从 remain 里减掉。
	// TODO 5：最后一份不抽，直接等于剩下的 remain。
	// TODO 6：调用一次 rng.Shuffle(count, ...) 打乱顺序后返回。
	return nil, nil
}
