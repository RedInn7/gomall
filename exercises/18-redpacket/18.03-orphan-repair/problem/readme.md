# 18.03：孤儿补领与过期退款

## 题目背景

12:00:00，用户 101 从 Redis 抢到 30 元，服务器随即断电。这时：

- 份额里已经没有这 30 元；
- 数据库里没有他的领取记录，钱包没到账；
- 名单上挂着 `101 -> 3000:1732449600`，他再点只会看到“已领取过”。

这一份叫**孤儿红包**。名单是唯一还记得这笔钱的地方，后台对账任务要靠它把钱补给 101：

| 时间 | 发生了什么 | 名单里 101 这一行 | 数据库 |
| --- | --- | --- | --- |
| 12:00:00 | 抢到 30 元，断电 | `3000:1732449600` | 没有记录 |
| 12:00:40 | 对账扫到，才 40 秒，不动 | `3000:1732449600` | 没有记录 |
| 12:02:40 | 再扫，超过 1 分钟，先加 `:r` | `3000:1732449600:r` | 没有记录 |
| 12:02:40 | 替他跑一遍领取事务 | `3000:1732449600:r` | 有记录，到账 30 元 |

为什么要先加 `:r`？因为原来的请求可能没死，只是慢。它醒来后发现事务失败，会想把 30 元放回 Redis。如果对账同时在补发，同一份钱就会既到账、又回到池子被别人抢走。`:r` 表示“这一份由对账处理”，原请求看到它就停手。

红包过期时还有一个顺序问题。100 元红包到期，A、B 各领 30 元，C 抢到 20 元但成了孤儿。如果先退剩余，会退 100 − 60 = 40 元，红包结束，C 再也补不进去；先补 C，再退 100 − 80 = 20 元，才是对的。

## 题目描述

只修改 `repair.go`，完成六个函数：

```go
func (c *Cache) Rollback(userID uint, amount int64) error
func (c *Cache) LockForRepair(userID uint, raw string) bool
func (d *Store) RefundLeft() int64
func (s *Service) Reconcile(now int64) ReconcileResult
func (s *Service) Compensate(userID uint, amount int64, txErr error) (int64, error)
func (s *Service) Expire(now int64) (int64, error)
```

`model.go` 是写好的内存模型，不用改：`Cache` 模拟 Redis，`Store` 模拟 MySQL，两边各有一把锁，互相不能一起提交。建议按上面的顺序写，前三个各自在一把锁里完成，后三个只调用现成方法，不直接加锁。

## 完成条件

### Cache.Rollback：慢请求想把份额放回去

1. 名单上没有这个人：已经回补过，返回 `nil`，不放回。
2. 名单项以 `:r` 结尾：返回 `ErrClaimRepairing`，份额和名单都不动。
3. 其余情况：`amount` 放回 `amounts` 头部，删除名单项，返回 `nil`。

### Cache.LockForRepair：对账抢占这一份

1. `raw` 是对账刚才读到的原始值。当前名单项不存在，或者和 `raw` 不相等，返回 `false`，不做修改。不相等说明原请求已经回补，用户可能又抢了新的一份。
2. 相等就在末尾加 `:r`，返回 `true`。
3. `raw` 本来就带 `:r` 且和当前值相等时，说明上一轮抢占后没补成，返回 `true`，不再加第二个 `:r`。

### Store.RefundLeft：退剩余

1. 状态不是 `active`（已退款或已抢完）返回 0，什么都不改。
2. `left = total − 所有领取记录金额之和`，只看数据库，不看 Redis 剩多少。
3. 状态改成 `refunded`，`escrow` 减 `left`，`refunded` 加 `left`，返回 `left`。

### Service.Reconcile：对账一轮

1. 红包不在进行中，返回空结果，名单不动。
2. 逐条看名单。**先查库**：已有领取记录的跳过，不加 `:r`。
3. `now - 抢到时间 < 60`（`ClaimOrphanGrace`）算在途，`Pending = true`，其他都不动。正好 60 秒就算孤儿。
4. **再抢占**：`LockForRepair` 返回 `false` 时记 `Pending = true`，跳过这一份。名单项刚被别人改过：可能是原请求回补了，也可能是另一个任务（对账和过期回收会同时跑）正在补，这里分不清，所以本轮不下结论，过期退款也要等下一轮。
5. **最后补发**：`Store.ClaimTx(用户, 名单上的金额)`，成功则 `Repaired` 加 1。
6. 补发返回 `ErrEnded`，说明红包已经结束，停止本轮，不算 `Pending`。
7. 补发返回其他错误，再用 `GetClaim` 查一次：库里有记录说明原请求刚好提交了，跳过；没有才记 `Pending = true`。`:r` 留着不删，下一轮接着补。

重复运行时，已经补过的份不会再发，也不再计入 `Repaired`。

### Service.Compensate：慢请求的领取事务报错之后

1. 先 `GetClaim`，库里有记录就返回库里的金额和 `nil`。
2. `txErr` 是 `ErrEnded`，不回补，返回 0 和 `txErr`。
3. 调 `Cache.Rollback`。如果返回 `ErrClaimRepairing`，**再查一次** `GetClaim`：对账已经补上了，就返回库里的金额和 `nil`。
4. 其余情况返回 0 和 `txErr`。对账抢占了、但还没补完，也走这里；用户稍后会收到这笔钱。

### Service.Expire：过期回收

1. `now < ExpireAt()` 返回 0 和 `ErrNotExpired`。正好等于到期时间就算过期。
2. 红包已不在进行中，返回 0 和 `nil`。
3. 先 `Reconcile`。结果里有 `Pending`，且过期不足 3600 秒（`RefundHold`），返回 0 和 `ErrRefundHeld`，这一轮不退。正好 3600 秒就不再等。
4. 再 `RefundLeft`，然后 `Cache.ReleaseLeft` 清掉没人抢的份额，返回退款金额和 `nil`。
5. 如果补完孤儿后红包正好领完，状态是 `finished`，退款金额是 0，不能改成 `refunded`。

### 资金守恒与并发

任何时刻都要满足：

```text
托管余额 escrow + 所有人已领金额 + 已退回发包人 refunded = 总额 total
```

测试会让 64 个协程同时对账、同时退款，以及 32 个慢请求回补和 32 个协程对账同时跑。最后每一份要么在池子里，要么在数据库里，不能两边都有。

## 调用样例

```go
s := &Service{
	Cache: NewCache([]int64{3000, 5000, 2000}),
	Store: NewStore(10000, 3, 1732536000), // 总额、份数、到期时间
}
amount, _ := s.Cache.Claim(101, 1732449600) // 抢到 3000 后进程断电

s.Reconcile(1732449640) // 40 秒：{Repaired:0 Pending:true}
s.Reconcile(1732449760) // 160 秒：{Repaired:1 Pending:false}
s.Reconcile(1732449880) // 再跑：{Repaired:0 Pending:false}

// 慢请求这时才醒来，想回补
s.Compensate(101, amount, errors.New("lock wait timeout"))
// 返回 3000, nil：对账已经补上了，按成功告诉用户

s.Expire(1732536000) // 到期：返回 7000, nil
```

## 约束与提示

- 不要在 `Reconcile`、`Compensate`、`Expire` 外面再包一把大锁。真实系统里 Redis 和 MySQL 之间没有共同的锁，本题练的就是没有这把锁时怎么办。
- `onClaimTx` 和 `onGetClaim` 是测试插入故障用的，实现里不要用。
- 教学简化：
  - `Expire` 用两个错误说明“没到期”和“先不退”，真实任务是扫描时过滤掉、或者直接跳过等下一轮；
  - 省略了真实代码里的“份额池丢失提前退款”、份额超出总额的作废处理，以及复式流水。

## 本地运行

```bash
go test -race -tags exercise ./exercises/18-redpacket/18.03-orphan-repair/problem
```
