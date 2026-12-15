# 16.03：优惠券核销与退券（参考实现）

`Redeem` 在一把锁里做三件事：先看这笔订单以前有没有核销过，再检查券，最后一起写券和订单记录。

- 订单记录必须先查。放在券状态之后，重试会先碰到“已使用”，正常用户就会收到报错。
- 门槛和减免都用 `SubtotalCents - PromoDiscountCents`，不用原价。
- 减免为 0 就不核销。无论是没到门槛，还是满减已经把金额减到 0，用掉这张券都没有意义。
- 所有检查都在写入之前，失败时券和订单记录保持原样。

`Release` 的条件是“已使用，并且正是被这笔订单用掉”，对应项目里 `WHERE used_order_id = ? AND status = used`。只判断“已使用”会出错：券退回后又给 1002 用了，1001 的重复关单消息会把它再退一次，同一张券就能用两回。

退券后订单记录不删除，只标记 `Released`。订单已经关闭，迟到的核销重试返回 `ErrOrderReleased`，不会把券重新占住。

```bash
go test -race -tags exercise ./exercises/16-promo-coupon/16.03-coupon-redeem/solution
```
