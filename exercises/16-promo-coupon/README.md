# 讲义 16：营销补贴

满减和优惠券都是平台在给订单付钱。这组练习按一笔订单的先后顺序拆成三步：先用纯计算选出能用的满减规则，再在并发下扣每日预算，最后在满减后的金额上核销用户的优惠券。三道题都用内存模型，不需要启动 MySQL、Redis 或 MQ。

| 作业 | 主要问题 | 题目 |
| --- | --- | --- |
| 16.01 满减引擎 | 购物车命中哪些规则，门槛和减免怎样基于同一个 base 计算，候选怎样排序 | [查看题目](./16.01-promo-engine/problem/readme.md) |
| 16.02 每日预算账本 | 零点并发扣预算怎样不超发，最优规则被抢光怎样降级，关单回收怎样只退一次、只退回同一天 | [查看题目](./16.02-budget-ledger/problem/readme.md) |
| 16.03 优惠券核销与退券 | 券门槛为什么按满减后的金额算，一张券怎样只用一次，迟到的重试和关单消息怎样不影响别的订单 | [查看题目](./16.03-coupon-redeem/problem/readme.md) |

建议按顺序做：16.01 的输出就是 16.02 的候选列表，16.02 的减免就是 16.03 里的 `PromoDiscountCents`。

运行学生版本（16.02 和 16.03 是并发题，需要通过竞态检测）：

```bash
go test -tags exercise ./exercises/16-promo-coupon/16.01-promo-engine/problem
go test -race -tags exercise ./exercises/16-promo-coupon/16.02-budget-ledger/problem
go test -race -tags exercise ./exercises/16-promo-coupon/16.03-coupon-redeem/problem
```

维护参考实现时把 `problem` 换成 `solution`。

每题只修改 `problem` 目录中带 TODO 的实现文件，不要修改测试、函数签名和错误变量。
