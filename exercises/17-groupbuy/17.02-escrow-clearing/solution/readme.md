# 17.02：成团清算（参考实现）

`MarkGroupSuccess` 在一个事务里先确认团仍是 `open` 且已满员，再逐个成员扣库存、转托管款、推进订单。任何一步返回错误，`Transaction` 丢弃整份副本。

关键行为：

- 收款和清算用不同的 `biz_type`，所以同一订单能各写一对流水；同一段重复执行会撞唯一索引；
- 成团只把钱从 `groupbuy_escrow` 转到 `merchant_escrow`，卖家钱包不变；
- 清算单记下这张订单有多少钱停在商户托管，订单完成后结算模块据此放款；
- 重复触发时团已经不是 `open`，直接返回 `(false, nil)`，不算错误；
- 每个 `AppendEntry` 的错误都往外返回，这是整体回滚的前提。

代码里先转钱、后改订单状态。两步在同一个事务里，先后不影响结果。这样写是为了让读代码的人看到：订单进入 `WaitShip` 的前提是钱已经到了商户托管。

运行参考实现及竞态检测：

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.02-escrow-clearing/solution
```
