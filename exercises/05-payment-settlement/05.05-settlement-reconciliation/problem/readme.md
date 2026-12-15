# 05.05：结算日终对账

日终任务需要核对托管账户支出、卖家入账、渠道、卖家身份和余额快照。线上一天可能有百万张清算单，逐单扫描全部流水会退化为 O(n×m)。

请实现 `Reconcile` 和 `radixSortIssues`。每个订单只报告优先级最高的问题；输出必须按订单号升序。索引及核对阶段要求 O(n+m)，排序不得使用比较排序。

只核对 `settled` 的清算单。问题按下面的优先级从高到低判断：

| 优先级 | 问题代码 | 什么情况 |
| ---: | --- | --- |
| 1 | `duplicate_record` | 同一订单有多张 settled 清算单 |
| 2 | `missing_entries` | 流水不是恰好两条 |
| 3 | `unbalanced` | 缺托管 debit 或卖家 credit，或金额不等于 `NetCents` |
| 4 | `seller_mismatch` | 卖家流水的 `UserID` 不是清算单上的卖家 |
| 5 | `channel_mismatch` | 流水渠道和清算单不同 |
| 6 | `balance_snapshot_mismatch` | 卖家变动后余额减变动前余额不等于 `NetCents` |

流水找不到任何清算单时单独报告 `orphan_entries`。

```bash
go test -tags exercise ./exercises/05-payment-settlement/05.05-settlement-reconciliation/problem
```
