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
	if count <= 0 || total < int64(count) {
		return nil, ErrRedPacketSplitInvalid
	}

	out := make([]int64, count)
	remain := total
	for i := 0; i < count-1; i++ {
		left := int64(count - i)
		// 二倍均值：先除后乘，total 很大时也不会溢出
		hi := remain/left*2 - 1
		// 保底：后面 left-1 份每份至少留 1 分
		if reserve := remain - (left - 1); hi > reserve {
			hi = reserve
		}
		amt := rng.Int63n(hi) + 1
		out[i] = amt
		remain -= amt
	}
	out[count-1] = remain // 最后一份不抽，拿走全部剩余

	rng.Shuffle(count, func(i, j int) {
		out[i], out[j] = out[j], out[i]
	})
	return out, nil
}
