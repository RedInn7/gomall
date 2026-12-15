# 18.01：二倍均值拆包

## 题目背景

小王往群里发了 10 元红包，拆 3 份。金额要随机，但有三条不能破：三份加起来必须正好 1000 分，每份至少 1 分，不能先抢的人把钱拿光。

最直接的写法是每次从“1 分到剩下的全部”里随机。第一个人可能一把拿走 900 分，后面两个人分 100 分。二倍均值法把每次的上限压到“当前剩余人均的 2 倍”，每个人的期望就都接近人均。

同一个 10 元红包走一遍：

| 第几份 | 剩余 | 还剩几份 | 人均（整数除法） | 抽取区间 | 抽中 |
| --- | ---: | ---: | ---: | --- | ---: |
| 1 | 1000 | 3 | 333 | [1, 665] | 300 |
| 2 | 700 | 2 | 350 | [1, 699] | 500 |
| 3 | 200 | 1 | 不抽 | 拿走全部剩余 | 200 |

最后把 `[300, 500, 200]` 打乱。前面几份抽得小时，最后一份会特别大，不打乱的话大额总是落在最后一个人手里。

## 题目描述

完成：

```go
func SplitRedPacket(total int64, count int, rng Rand) ([]int64, error)
```

金额单位是分。算法与 `repository/cache/redpacket.go` 的 `SplitRedPacket` 一致，只有一处不同：真实代码用包内的全局随机源并加锁，本题把随机源作为参数传进来，测试才能让它按剧本出数。

`Rand` 接口只有两个方法，`*math/rand.Rand` 可以直接传入：

```go
type Rand interface {
	Int63n(n int64) int64               // 返回 [0, n) 内的整数
	Shuffle(n int, swap func(i, j int)) // 打乱 n 个元素
}
```

## 完成条件

1. `count <= 0` 或 `total < count` 时返回 `nil` 和 `ErrRedPacketSplitInvalid`，不能调用 `rng`。`total` 等于 `count` 合法，每份正好 1 分。
2. 前 `count-1` 份依次抽取。设剩余 `remain` 分、还剩 `left` 份（含当前这份），上限 `hi = remain/left*2 - 1`。先做整数除法再乘 2：剩 5 分、3 份时人均是 1，上限是 1；先乘后除会算成 2，总额很大时还会溢出。
3. `hi` 不能超过 `remain-(left-1)`，给后面每份留够 1 分。
4. 当前这份等于 `rng.Int63n(hi) + 1`。每份只调用一次 `Int63n`，参数就是 `hi`。
5. 最后一份不抽，直接等于剩下的 `remain`。所以 `count` 为 1 时一次都不抽，整包给一个人。
6. 最后调用一次 `rng.Shuffle(count, ...)`，交换的是要返回的切片。
7. 返回的切片长度是 `count`，总和等于 `total`，每份至少 1 分。

关于第 3 条：只要第 2 条写对，`hi` 本来就不会超过这个数（`left >= 2` 且人均至少 1 分时，`人均*2-1` 总是小于等于 `remain-(left-1)`）。真实代码仍把它写出来当保险，将来有人把 2 倍改成 3 倍，也不会让后面的人一分不剩。因为它平时不起作用，测试也查不出你漏写了它，请自觉补上。

## 调用样例

```go
rng := rand.New(rand.NewSource(1))

got, err := SplitRedPacket(1000, 3, rng)
// len(got) == 3，三份之和 == 1000，err == nil

got, err = SplitRedPacket(888, 1, rng)
// got == []int64{888}

got, err = SplitRedPacket(9, 10, rng)
// got == nil，err == ErrRedPacketSplitInvalid
```

## 约束与提示

- 不要在函数里使用 `math/rand` 的全局函数或自己新建随机源。测试会检查同一个种子拆出同样的结果。
- 测试会记录每次 `Int63n` 收到的参数，并让随机数每次都取到最大或最小值。
- 这里不检查 200 元总额上限和 1000 份的份数上限，真实代码在发包接口里检查。
- `rng` 不会是 `nil`，也不会被多个协程共用。

## 本地运行

```bash
go test -tags exercise ./exercises/18-redpacket/18.01-split-amount/problem
```
