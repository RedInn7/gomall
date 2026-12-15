# 16.02：每日预算账本

## 题目背景

运营给规则 1“减 30 元”设了每日预算 300 元，只够 10 单；给规则 2“减 10 元”设了 200 元，够 20 单。昨天两条规则都花光了。

零点一过，64 个人同时下单。16.01 的引擎告诉每个人的都是同一句话：先试规则 1，不行再试规则 2。正确的结果是 10 单减 30 元、20 单减 10 元，剩下 34 单按原价。如果程序先读“还剩 30 元”，再去扣，几个人会同时读到同一个数，补贴就超过预算了。

第二个问题是关单。用户占了预算却没付钱，订单超时关闭后，这 30 元要还给规则。关单消息可能重复到达，只能还一次；昨天的订单今天才关，昨天的额度已经作废，不能加到今天的预算里。

## 题目描述

完成 `Ledger` 的三个方法：

```go
func (l *Ledger) Consume(ruleID, amount int64, now time.Time) error
func (l *Ledger) ApplyBest(candidates []Candidate, now time.Time) (Applied, error)
func (l *Ledger) Release(event ReleaseEvent) (bool, error)
```

已经给好的部分：

- `NewLedger(loc, rules...)` 创建账本，`loc` 是计算“今天是哪一天”的时区；
- `BudgetDay(now)` 返回 `now` 在账本时区里的日期，例如 `2026-11-11`；
- `Stop(ruleID)` 停用规则；
- `Snapshot()` 返回规则行和退还台账的副本。

每条规则用两个字段记账：`ConsumedToday` 是已用金额，`BudgetDate` 说明这个金额属于哪一天。

## 完成条件

### Consume：扣一条规则的预算

按下面的顺序判断，任何一步失败，规则行都保持原样：

1. `amount <= 0` 返回 `ErrInvalidAmount`。
2. 规则不存在、已停用，或 `now` 不在 `[StartAt, EndAt]` 内，返回 `ErrBudgetExhausted`。刚好等于 `StartAt` 或 `EndAt` 可以用。
3. `BudgetDate` 是今天时，已用额度取 `ConsumedToday`，否则按 0 算。
4. `DailyBudgetCents > 0` 且剩余额度小于 `amount`，返回 `ErrBudgetExhausted`。刚好用完是允许的。`DailyBudgetCents == 0` 表示不限，只累计、不拦截。
5. 累加超过 `int64` 返回 `ErrAmountOverflow`。第 4 步的比较也不能因溢出而误判。
6. 通过后写入 `ConsumedToday = 已用 + amount`、`BudgetDate = 今天`。

日期一律用 `BudgetDay(now)` 计算。UTC 时间 11 月 10 日 17:30 在北京时间账本里已经是 11 月 11 日。

跨天但扣不到时也不能改规则行。例如预算 30 元、昨天用了 25 元，今天第一单要扣 30.01 元：返回 `ErrBudgetExhausted`，规则行仍是“昨天，25 元”。

### ApplyBest：按顺序降级

1. 依次对候选调用 `Consume`，第一条成功的就是结果，返回规则 ID、减免金额和扣预算的日期。后面的候选不再扣。
2. 只有 `ErrBudgetExhausted` 才试下一条；其他错误立刻返回零值 `Applied` 和该错误。
3. 全部扣不到，或候选为空时，返回零值 `Applied` 和 `nil`，表示按原价下单。预算没了不能让用户下不了单。

### Release：关单退预算

1. `OrderID <= 0` 返回 `false, ErrInvalidOrder`。
2. `RuleID == 0` 或 `DiscountCents <= 0` 表示订单没用满减，返回 `false, nil`，不写台账。
3. 该订单已有台账，返回 `false, nil`，什么都不改。
4. 规则存在、规则行的 `BudgetDate` 等于事件的 `BudgetDate`，并且 `ConsumedToday >= DiscountCents` 时，把金额减回去，`Restored = true`，返回 `true, nil`。
5. 第 4 步任一条件不满足，都不改规则行，返回 `false, nil`，但仍要写一行 `Restored = false` 的台账。
6. 规则已经停用也要照常退。停用只影响新订单。

第 4 步比较的是规则行上的日期，不是当前时间。过了零点但今天还没人下单时，规则行仍停在昨天，昨天的订单可以正常退回去。

### 并发要求

“读规则行、检查、写回”必须在同一个临界区内。测试会检查：

- 零点后 64 单并发，恰好 10 单用规则 1、20 单用规则 2、34 单原价；
- 同一订单的关单事件并发到达 64 次，只退一次；
- 下单和关单同时进行，最后 `ConsumedToday` 等于未关闭订单的减免总和；
- `Snapshot` 返回副本，修改它不影响账本。

## 调用样例

```go
l := NewLedger(loc, rule1, rule2) // 规则 1 预算 3000，规则 2 预算不限
candidates := []Candidate{{RuleID: 1, DiscountCents: 3000}, {RuleID: 2, DiscountCents: 1000}}

first, _ := l.ApplyBest(candidates, now)  // {1 3000 2026-11-11}
second, _ := l.ApplyBest(candidates, now) // {2 1000 2026-11-11}，规则 1 已用完

event := ReleaseEvent{OrderID: 1001, RuleID: 1, DiscountCents: 3000, BudgetDate: "2026-11-11"}
l.Release(event) // true, nil：规则 1 回到 0
l.Release(event) // false, nil：重复消息
```

## 与项目代码的差别

对应 `internal/promo/repo.go` 的 `AtomicConsumeBudget`、`RestoreBudget`，`internal/promo/service.go` 的 `ReleaseDiscount`，以及 `internal/order/service.go` 的 `applyDiscountsInTx`。本题做了这些简化：

- 项目用一条条件 UPDATE 保证原子，用 `promo_release.order_id` 唯一索引去重；本题用一把互斥锁代替。
- 项目的扣预算和建单在同一个事务里，重复建单由订单表拦住，所以 `ApplyBest` 不接收订单号，也不负责去重。
- 项目兼容没带预算日期的旧消息（按旧口径直接退），本题不考虑。
- 项目的 `amount <= 0` 直接当作没有满减；本题返回 `ErrInvalidAmount`，用来练习“哪些错误可以降级”。

## 本地运行

```bash
go test -race -tags exercise ./exercises/16-promo-coupon/16.02-budget-ledger/problem
```
