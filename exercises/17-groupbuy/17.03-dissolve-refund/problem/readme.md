# 17.03：超时散团与退款

## 题目背景

3 人团，拼团价 80 元，24 小时只来了 2 个人。定时任务要把团散掉：两张订单关闭，两笔 80 元退回钱包，两件预占的库存还回去。

这里容易出四种错：

- 订单关了，退款放在后面单独执行，执行前服务重启，钱一直没退；
- “散团”消息被投递两次，同一个人收到 160 元；
- 散团的同时团刚好满员成团，钱既转给了商户托管，又退回了买家；
- 库存按成员人数归还，其中一张订单早就被别的流程关掉并还过库存，于是多还了一件，下一位顾客买到一件不存在的货。

## 题目描述

完成下面三个函数：

```go
func RefundFromEscrow(tx *State, userID uint, amountCents int64, refOrderID uint) error
func (s *Store) Dissolve(groupID uint, toStatus string) (bool, error)
func (s *Store) HandleExpiredEvent(groupID uint) error
```

`Dissolve` 同时服务两个入口：超时散团传 `expired`，人工关团传 `closed`。两个入口 `ExpireGroup`、`CloseGroup` 题目已经写好。

```text
一个数据库事务：
  团 open -> expired / closed
  每张 WaitGroup 订单 -> Closed，并退款
  成员 -> refunded
  写一条 groupbuy.expired 事件
提交成功之后：
  按实际关掉的订单数归还库存预占
```

## 已有接口与数据

- `Store.Transaction(fn)`：在数据副本 `tx` 上执行 `fn`，返回 `nil` 整体提交，返回错误整体丢弃。`fn` 里不能再调用 `Transaction` 或 `Snapshot`，否则会死锁。
- `State.AppendEntry(e)`：追加一条流水。同一订单、同一方向、同一 `BizType` 重复时返回 `ErrDuplicateEntry`。测试也会让它在某一次写入时返回 `ErrInjectedFailure`。
- `State.HasEntry(refOrderID, direction, bizType)`：查询流水是否已经存在。
- `State.Events`：outbox 表，每个元素是一条 `groupbuy.expired` 事件的团 ID。
- `Store.ReleaseReservation()`：把 1 件库存从 `Reserved` 还到 `Available`。它模拟 Redis：**立刻生效，事务回滚时不会恢复**；只要 `Reserved` 有余量就会还，不知道还的是不是你的那一件。本题只有一种商品。
- `Store.Join`、`Store.MarkGroupSuccess`：题目已实现，用来准备数据和制造竞争。

## 完成条件

### RefundFromEscrow

1. 这张订单已有 `groupbuy_refund` 的 credit 流水：已经退过，返回 `nil`，什么都不改。
2. 用户没有钱包：返回 `ErrUserNotFound`。
3. 钱包加上 `amountCents`，写两条 `groupbuy_refund` 流水，先后不限：
   - `groupbuy_escrow` debit，`UserID` 和 `BalanceAfterCents` 都是 0；
   - 成员 `user_wallet` credit，`BalanceAfterCents` 填退款后的余额。
4. 任何一条流水写失败都返回该错误。

### Dissolve

1. 团不存在：返回 `(false, ErrGroupNotFound)`。
2. 团不是 `open`：什么都不改，返回 `(false, nil)`。已成团、已散团、已关团都走这一条。
3. 团是 `open` 就可以散，不检查人数和截止时间。满员但还没成团的团，运营也可以关。
4. 成员全部改成 `refunded`。订单不存在，或者已经不是 `WaitGroup`，跳过这张订单：不改状态、不退款、不计数。
5. 仍是 `WaitGroup` 的订单改成 `Closed`，在同一个事务里退款。
6. 同一个事务里写一条本团的事件。
7. 任何一步失败返回 `(false, 错误)`：钱、订单、团、事件全部恢复原样，**库存一件都不能还**。故障排除后再调用一次可以正常散团。
8. 提交成功后，按第 5 步实际关掉的订单数调用 `ReleaseReservation`，返回 `(true, nil)`。

### HandleExpiredEvent

消息队列可能重复投递同一条事件，这个函数执行多少次结果都一样。

1. 团不存在，或状态不是 `expired` / `closed`：返回 `nil`，什么都不改。
2. 对每个成员的订单调用 `RefundFromEscrow`，不管订单现在是什么状态。订单不存在就跳过。
3. 不改团、订单、成员的状态，不归还库存，不写事件。

正常情况下退款在 `Dissolve` 里已经完成，消息到了也没有事可做。它的用处是补漏：订单被别的流程关掉却没退款时，由它把钱退上。

### 并发要求

- 64 个请求同时散一个团，只有 1 次返回 `true`，每人只退一次，库存只还一次。
- `MarkGroupSuccess`、`Dissolve`、`HandleExpiredEvent` 同时执行，团只有一个终态：
  - 成团：`merchant_escrow` 收到全部货款，没有人退款；
  - 散团：每人全额退回，`merchant_escrow` 为 0。
- 两种终态下 `groupbuy_escrow` 都归零。例外只有一种：订单被别处关掉又没退款，这笔钱要等 `HandleExpiredEvent` 补退之后才归零。

## 调用样例

3 人团来了 2 个人，拼团价 8000 分，两人钱包付款后各剩 92000 分。库存 `Available=4, Reserved=6`，其中 4 件是其他订单预占的：

```go
s.Dissolve(1, GroupExpired)  // true, nil
// 两人钱包都是 100000，groupbuy_escrow 0，两张订单 Closed
// 库存 Available=6, Reserved=4：只还了本团的 2 件

s.Dissolve(1, GroupExpired)  // false, nil
s.HandleExpiredEvent(1)      // nil，钱不变
s.CloseGroup(1)              // ErrGroupClosed：告诉运营团已经结束
```

其中一张订单事先被别处关掉、预占也还过，但没退款：

```text
Dissolve            只退另一个人，只还 1 件库存，groupbuy_escrow 剩 8000
HandleExpiredEvent  补退这 8000，groupbuy_escrow 归零，库存不动
```

## 和真实代码的对应

| 本题 | 真实代码 |
| --- | --- |
| `RefundFromEscrow` | `internal/groupbuy/settle.go` 的 `refundFromEscrow` |
| `Dissolve` | `internal/groupbuy/service.go` 的 `dissolveGroup` |
| `HandleExpiredEvent` | `settle.go` 的 `SettleExpiredRefund`，由 `consumer.go` 调用 |

本题做了这些简化：

- 用“改副本再整体替换”代替数据库事务，用一把锁代替行锁。
- 哪些团该散由定时任务决定：过期且没满员的团由散团任务扫描；满员但补成团时库存不足、又已过期的团，由补成团任务散掉。本题不实现扫描。
- 省略关团原因、操作人，以及事件里的散团原因。
- 真实的库存归还可能失败，失败只记日志，由库存对账回收。本题的归还总是成功。
- 当前项目里没有别的流程会关 `WaitGroup` 订单，“跳过已关订单”是防御性的写法。
- 金额都大于 0，不考虑余额溢出。

## 本地运行

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.03-dissolve-refund/problem
```
