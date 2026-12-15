# 17.02：成团清算，托管的钱转到下一站

## 题目背景

2 人团，拼团价 80 元。团长开团时付了 80 元，但这时还不知道能不能凑齐，这笔钱不能给卖家。它先放在拼团托管账户 `groupbuy_escrow`。

第二个人付款后团满了，两笔 80 元要从 `groupbuy_escrow` 转到商户托管账户 `merchant_escrow`，两张订单从“等成团”变成“等发货”。

卖家此时仍然拿不到钱。货还没发，买家可能在发货前退款。如果成团时就把 160 元打进卖家钱包，卖家提现后买家再退款，平台就要自己垫钱。所以成团只是把钱换了一个托管账户，订单完成之后才由结算模块打给卖家，也就是讲义 05 的内容。

## 题目描述

完成下面三个函数：

```go
func CollectToEscrow(tx *State, userID uint, amountCents int64, refOrderID uint) error
func ClearToMerchantEscrow(tx *State, o Order) error
func (s *Store) MarkGroupSuccess(groupID uint) (bool, error)
```

钱的走向：

```text
参团：成员钱包          ──8000──> groupbuy_escrow   biz_type = groupbuy_pay
成团：groupbuy_escrow  ──8000──> merchant_escrow   biz_type = groupbuy_settle
完成：merchant_escrow  ──8000──> 卖家钱包           讲义 05，本题不做
```

每一次转移写两条流水：出钱的账户记 `debit`，收钱的账户记 `credit`，金额相等。托管账户的余额就是它的 `credit` 合计减 `debit` 合计。

## 已有接口与数据

- `Store.Transaction(fn)`：在数据副本 `tx` 上执行 `fn`。`fn` 返回 `nil` 就整体提交，返回错误就整体丢弃。`fn` 里只能改 `tx`，不能再调用 `Store` 的方法，否则会死锁。
- `State.AppendEntry(e)`：追加一条流水。同一订单、同一方向、同一 `BizType` 只能有一条，重复返回 `ErrDuplicateEntry`。测试也会让它在某一次写入时返回 `ErrInjectedFailure`。
- `State.CreateClearing(c)`：新建清算单，一张订单只能有一张，重复返回 `ErrDuplicateClearing`。
- `Store.Join(groupID, userID)`：题目已实现。它在一个事务里建订单、占名额、写成员，最后调用你写的 `CollectToEscrow`。

回滚由 `Transaction` 完成，但前提是你把错误返回给它。忽略任何一个 `AppendEntry` 的错误，事务都会提交一半的账。

## 完成条件

### CollectToEscrow

1. `tx.Wallets` 里没有这个用户：返回 `ErrUserNotFound`。
2. 余额小于 `amountCents`：返回 `ErrInsufficientBalance`。余额正好等于时可以付款，付完为 0。
3. 扣减钱包，按顺序写两条 `groupbuy_pay` 流水：
   - 成员 `user_wallet` debit，`UserID` 填成员，`BalanceAfterCents` 填扣款后的余额；
   - `groupbuy_escrow` credit，`UserID` 和 `BalanceAfterCents` 都是 0。
4. 任何一条流水写失败都返回该错误。同一订单重复收款会得到 `ErrDuplicateEntry`，事务回滚后钱包不会被扣第二次。

### ClearToMerchantEscrow

1. 建一张 `Status=cleared` 的清算单，买家、卖家、金额取自订单。
2. 按顺序写两条 `groupbuy_settle` 流水：`groupbuy_escrow` debit、`merchant_escrow` credit，金额都是 `o.MoneyCents`。系统账户的 `UserID` 和 `BalanceAfterCents` 都是 0。
3. 不碰任何钱包，包括卖家的。

### MarkGroupSuccess

1. 团不存在：返回 `(false, ErrGroupNotFound)`。
2. 团不是 `open`，或 `CurrentCount < TargetCount`：什么都不改，返回 `(false, nil)`。重复触发走的就是这一条。
3. 不看 `ExpireAt`。参团时已经保证满员发生在截止之前，过了截止时间才来成团，只说明上一次成团失败了。
4. 按成员顺序逐个处理，任何一步失败都返回 `(false, 错误)`，整个团恢复原样：

| 步骤 | 失败时返回 |
| --- | --- |
| 读成员的订单 | `ErrOrderMissing` |
| 商品库存 `Stock` 扣 1 件，不足 1 件不能扣 | `ErrStockShort` |
| 调用 `ClearToMerchantEscrow` | 原样返回它的错误 |
| 订单必须是 `WaitGroup`，改成 `WaitShip` | `ErrOrderState` |
| 成员状态改成 `succeed` | 无 |

5. 全部成功后团改成 `success`，返回 `(true, nil)`。

### 重复与并发

- 64 个请求同时触发同一个团成团，只有 1 次返回 `true`，其余返回 `(false, nil)`。流水、清算单、库存都只变一次。
- 处理到第二个成员才失败，第一个成员已经做的事也要撤销。故障排除后再调用一次可以正常成团。

## 调用样例

2 人团，拼团价 8000 分，团长和买家钱包各有 100000 分，卖家钱包 0，库存 5 件：

```go
s.Join(1, leader)       // 团长钱包 92000，groupbuy_escrow 8000
s.Join(1, buyer)        // 买家钱包 92000，groupbuy_escrow 16000
s.MarkGroupSuccess(1)   // true, nil
// groupbuy_escrow 0，merchant_escrow 16000，卖家钱包 0，库存 3
// 两张订单都是 WaitShip，各有一张 cleared 清算单
s.MarkGroupSuccess(1)   // false, nil，数据不变
```

一张订单（订单号 101）在整个过程中的流水：

| 账户 | 方向 | 金额 | biz_type |
| --- | --- | ---: | --- |
| user_wallet（团长） | debit | 8000 | groupbuy_pay |
| groupbuy_escrow | credit | 8000 | groupbuy_pay |
| groupbuy_escrow | debit | 8000 | groupbuy_settle |
| merchant_escrow | credit | 8000 | groupbuy_settle |

## 和真实代码的对应

| 本题 | 真实代码 |
| --- | --- |
| `CollectToEscrow` | `internal/groupbuy/settle.go` 的 `collectToEscrow` |
| `ClearToMerchantEscrow` | `clearToMerchantEscrow`，内部调用 `internal/clearing` 的 `RecordClearedFromSystemTx` |
| `MarkGroupSuccess` | `internal/groupbuy/service.go` 的 `MarkGroupSuccess` |

本题做了这些简化：

- 用“改副本再整体替换”代替数据库事务，用一把锁代替行锁。
- 省略 outbox 事件，以及提交之后把 Redis 预占改成已售的步骤。
- 拼团价由商品配置，开团时已保证大于 0，本题的数据都满足这一点，也不考虑余额溢出。
- 真实余额是加密存储的，本题用明文。
- `Join` 只检查状态和人数，完整的参团判断见 17.01。

## 本地运行

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.02-escrow-clearing/problem
```
