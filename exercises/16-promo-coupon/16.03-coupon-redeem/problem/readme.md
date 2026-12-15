# 16.03：优惠券核销与退券

## 题目背景

小王买了 100 元的商品，满减先减了 20 元，他又选了一张“满 80 减 30”的优惠券。券看的是满减之后的 80 元，刚好到门槛，于是再减 30 元，实付 50 元。

如果满减减了 20.01 元，只剩 79.99 元，这张券就不能用。此时要明确告诉小王用不了，不能悄悄按没有券的价格收钱，因为券是他自己选的。

接下来还有几种情况要处理：

- 他开了两个页面，同时用同一张券下两笔订单，只能有一笔成功；
- 下单请求超时后自动重试，不能因为“券已使用”而报错，占用这张券的就是他自己；
- 订单 1001 没付款被关闭，券退回来后用在了订单 1002。这时 1001 的关单消息又到了一次，不能把 1002 正在用的券退掉。

## 题目描述

完成一个函数和两个方法：

```go
func ComputeDiscount(coupon Coupon, base int64) int64
func (s *Store) Redeem(req RedeemRequest, now time.Time) (Redemption, error)
func (s *Store) Release(couponID, orderID int64, now time.Time) bool
```

`NewStore(coupons...)` 放入若干张券，`Snapshot()` 返回券和订单记录的副本。满减由 16.01 和 16.02 算好，通过 `PromoDiscountCents` 传进来。

## 完成条件

### ComputeDiscount：券能减多少

`base` 是满减之后的金额。

1. `base <= 0` 或 `base < ThresholdCents` 返回 0；刚好等于门槛算达到。
2. 满减券（`TypeAmount`）减 `Amount` 分，最多减到 `base`；`Amount <= 0` 返回 0。
3. 折扣券（`TypeDiscount`）的 `Amount = 85` 表示 85 折，减免为 `base * (100 - Amount) / 100`，向下取整。9.99 元打 85 折，减 149 分。
4. 折扣券的 `Amount` 必须大于 0 且小于 100，否则返回 0；`base` 很大时结果也要准确。
5. 不认识的 `Type` 返回 0。

### Redeem：核销

按下面的顺序判断，先碰到哪个错误就返回哪个：

| 顺序 | 情况 | 返回 |
| --- | --- | --- |
| 1 | 订单、用户、券 ID 有一个 `<= 0`；`SubtotalCents <= 0`；`PromoDiscountCents` 为负或大于 `SubtotalCents` | `ErrInvalidRequest` |
| 2 | 该订单核销过，但这次请求的参数不同 | `ErrRedeemConflict` |
| 3 | 该订单核销过，参数相同，券已经随关单退回 | `ErrOrderReleased` |
| 4 | 该订单核销过，参数相同，没有退券 | 第一次的结果，`nil` |
| 5 | 券不存在 | `ErrCouponNotFound` |
| 6 | 券不属于 `UserID` | `ErrNotOwner` |
| 7 | 券的状态是 `StatusUsed` | `ErrCouponUsed` |
| 8 | 券的状态是 `StatusExpired`，或 `now >= ExpireAt` | `ErrCouponExpired` |
| 9 | 按满减后的金额算，券的减免是 0 | `ErrThresholdNotMet` |

全部通过后，把券改成 `StatusUsed`，写入 `UsedOrderID = OrderID`、`UsedAt = now`，保存订单记录，并返回：

```text
base       = SubtotalCents - PromoDiscountCents
FinalCents = base - CouponDiscountCents
```

补充几点：

- 到期那一刻就不能用了，前一纳秒还可以。
- 第 4 行的重试不看 `now`。重试到达时券已过期，也返回第一次的结果。
- 无门槛的大额券可以把实付减到 0，不能减成负数。
- 失败的核销不改券，也不留订单记录，同一订单可以修正金额后再来。

`ErrCouponNotFound`、`ErrNotOwner`、`ErrCouponUsed`、`ErrCouponExpired` 都包着 `ErrCouponUnavailable`，直接返回题目给的变量即可。

### Release：退券

1. 只有状态是 `StatusUsed`，并且 `UsedOrderID` 等于这次的 `orderID`，才能退。券不存在、没被使用、被别的订单使用、重复调用，都返回 `false`，状态不变。
2. 退的时候券还没过期（`now < ExpireAt`），状态回到 `StatusUnused`；已过期就改成 `StatusExpired`。
3. 清空 `UsedOrderID` 和 `UsedAt`，把订单记录的 `Released` 设为 `true`，返回 `true`。订单记录要保留，第 2、3 行的判断靠它。

### 并发要求

“查订单记录、查券、写回”必须在同一个临界区内。测试会检查：

- 64 笔订单并发使用同一张券，只有 1 笔成功，其余返回 `ErrCouponUsed`；
- 同一订单并发重试 64 次，每次都拿到相同结果；
- 同一订单并发退券 64 次，只有 1 次返回 `true`；
- `Snapshot` 返回副本，修改它不影响内部状态。

## 调用样例

```go
// 券 501：用户 11 的“满 80 减 30”，明天到期
s := NewStore(coupon)
req := RedeemRequest{OrderID: 1001, UserID: 11, CouponID: 501, SubtotalCents: 10000, PromoDiscountCents: 2000}

s.Redeem(req, now) // {CouponDiscountCents:3000 FinalCents:5000}, nil
s.Redeem(req, now) // 同一订单重试，结果相同

req.OrderID = 1002
s.Redeem(req, now) // ErrCouponUsed

s.Release(501, 1001, now) // true，券可以再用
s.Redeem(req, now)        // 订单 1002 核销成功
s.Release(501, 1001, now) // false，1001 的重复消息退不动 1002 的券
```

## 与项目代码的差别

对应 `internal/coupon/model.go` 的 `ComputeDiscount`，`internal/coupon/repo.go` 的 `UseInTx`、`ReleaseForOrderInTx`，以及 `internal/order/service.go` 的 `quoteOrder`、`applyDiscountsInTx`。本题有这些不同：

- 项目把不存在、非本人、已使用、已过期合并成一个 `ErrCouponUnavailable`；本题拆开，方便看清每个条件，同时仍能用 `errors.Is` 按一个错误判断。对外接口最好保持合并，否则别人可以借此探测券 ID 是否存在。
- 项目的 `UseInTx` 不识别重试。核销和建单在同一个事务里，排队下单靠“一个 ticket 只建一张单”去重；本题没有订单表，所以用订单记录来做这件事。
- 项目把金额规则放在批次表 `CouponBatch`，本题直接放进 `Coupon`。
- 项目的 `Release` 没有返回值，重复调用就是影响 0 行；本题返回 `bool`，方便检查只退了一次。
- 项目没有处理折扣乘法溢出，本题要求处理。

## 本地运行

```bash
go test -race -tags exercise ./exercises/16-promo-coupon/16.03-coupon-redeem/problem
```
