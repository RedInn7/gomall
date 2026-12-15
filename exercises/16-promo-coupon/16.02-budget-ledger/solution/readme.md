# 16.02：每日预算账本（参考实现）

`Consume` 在一把锁里完成读取、检查和写回，对应项目里的一条条件 UPDATE。`used` 是局部变量：跨天时它从 0 开始，但规则行要等全部检查通过才写，所以扣不到的时候不会留下“日期改了、钱没扣”的半成品。

`ApplyBest` 每次只锁一条规则，按顺序试。它只把 `ErrBudgetExhausted` 当作“换下一条”，其他错误直接返回，由下单事务回滚。

`Release` 先看台账，再退预算，最后写台账，三步在同一把锁里：

- 台账按订单 ID 去重，重复消息直接返回 `false`；
- 只有规则行还停在扣预算的那一天，才把金额减回去；
- 跨天的订单也写台账，`Restored = false`，财务能看出这笔额度是作废，不是漏退；
- 不检查规则是否停用，否则停用前下的单关掉后，预算就收不回来。

```bash
go test -race -tags exercise ./exercises/16-promo-coupon/16.02-budget-ledger/solution
```
