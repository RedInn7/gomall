# 16.01：满减引擎

## 题目背景

小王的购物车里有两件 30 元的手机壳（类目 10）和一副 90 元的耳机（类目 20），合计 150 元。此刻有三条满减规则：

| 规则 | 作用范围 | 内容 | 能减多少 |
| --- | --- | --- | --- |
| A | 全场 | 满 150 减 20 | 合计 150 元，刚好到门槛，减 20 元 |
| B | 类目 10 | 满 100 减 50 | 类目 10 只有 60 元，没到门槛，不能用 |
| C | 商品“耳机” | 满 90 打 9 折 | 耳机 90 元，减 9 元 |

规则 B 最容易算错。如果拿整单的 150 元去比门槛，就会减 50 元，变成“用耳机凑单，减的却是手机壳”。所以每条规则都要先算出自己作用范围内的合计，下文叫 `base`，门槛和减免都用这一个数。

一笔订单只能用一条满减。引擎仍然要把能用的规则全部排好返回（这里是 A、C），因为 A 的预算可能在下单那一刻被别人抢光，下单流程要接着试 C。扣预算是 16.02 的内容，本题只做计算。

金额都以“分”为单位，150 元写作 `15000`。

## 题目描述

完成四个函数：

```go
func ApplicableSubtotal(items []CartItem, rule Rule) (int64, error)
func ComputeDiscount(base int64, rule Rule) int64
func BudgetAllows(rule Rule, discount int64, today string) bool
func RankCandidates(items []CartItem, rules []Rule, today string) ([]Candidate, error)
```

传进来的 `rules` 已经由查询筛过：都是生效状态，并且在活动时间内。本题不用再判断这两项。

## 完成条件

### ApplicableSubtotal：算 base

1. 先检查全部商品：`UnitCents <= 0` 或 `Quantity <= 0` 时返回 `0, ErrInvalidItem`。不在作用范围内的商品也要检查。
2. 再累加命中的商品。全场规则全部命中；类目规则比较 `CategoryID == ScopeRefID`；商品规则比较 `ProductID == ScopeRefID`；不认识的 `Scope` 一件都不命中。
3. 单行 `UnitCents * Quantity` 或累加结果超过 `int64` 时返回 `0, ErrAmountOverflow`。刚好等于 `math.MaxInt64` 是合法的。
4. 同时有非法商品和溢出时，返回 `ErrInvalidItem`。

### ComputeDiscount：算减免

1. `base <= 0` 或 `base < ThresholdCents` 返回 0。`base` 刚好等于门槛算达到。
2. 满减（`RuleTypeAmount`）减 `DiscountCents`，最多减到 `base`；`DiscountCents <= 0` 返回 0。
3. 折扣（`RuleTypeDiscount`）的 `DiscountBps` 是折后比例，`9000` 表示 9 折，减免为 `base * (10000 - DiscountBps) / 10000`，向下取整。99.99 元打 9 折，减 999 分，不是 1000 分。
4. `DiscountBps` 必须大于 0 且小于 10000，否则返回 0。
5. `base` 接近 `math.MaxInt64` 时，折扣结果仍要准确。
6. 不认识的 `RuleType` 返回 0。

### BudgetAllows：看预算

1. `DailyBudgetCents == 0` 表示不限，返回 `true`。
2. `BudgetDate == today` 时，已用额度是 `ConsumedToday`；日期不是今天，说明今天还没人用过，已用额度按 0 算。
3. 剩余额度刚好等于 `discount` 时返回 `true`，少一分返回 `false`。预算不够就整条不用，不做“剩多少减多少”。
4. 数值很大时判断不能因为加法溢出而出错。

### RankCandidates：排候选

1. 先按全场口径检查整个购物车。有非法商品或整车合计溢出时，返回 `nil` 和对应错误，即使 `rules` 是空的，或规则只命中其中一件商品。
2. 留下减免大于 0、并且预算够的规则。一件商品都没命中的规则减免是 0，门槛为 0 也不能成为候选。
3. 按减免从大到小排；减免相同时，ID 小的在前。`rules` 的传入顺序不固定。
4. 返回全部候选，不是只返回第一名。没有候选时返回空列表和 `nil`。
5. 不能修改传入的 `rules`。

## 调用样例

```go
items := []CartItem{
    {ProductID: 1, CategoryID: 10, UnitCents: 3000, Quantity: 2},
    {ProductID: 2, CategoryID: 20, UnitCents: 9000, Quantity: 1},
}
rules := []Rule{
    {ID: 1, RuleType: RuleTypeAmount, Scope: ScopeAll, ThresholdCents: 15000, DiscountCents: 2000},
    {ID: 2, RuleType: RuleTypeAmount, Scope: ScopeCategory, ScopeRefID: 10, ThresholdCents: 10000, DiscountCents: 5000},
    {ID: 3, RuleType: RuleTypeDiscount, Scope: ScopeProduct, ScopeRefID: 2, ThresholdCents: 9000, DiscountBps: 9000},
}

got, err := RankCandidates(items, rules, "2026-11-11")
// got = [{RuleID:1 DiscountCents:2000} {RuleID:3 DiscountCents:900}]，err = nil
```

## 与项目代码的差别

对应 `internal/promo/service.go` 的 `RankPromoRules`、`applicableSubtotal`、`computeDiscountOnBase` 和 `budgetAllows`。为了能单独练习，这里有三处不同：

- 项目里非法单价在查商品表时就拒单，引擎不再检查，也没有处理溢出；本题要求显式返回错误。
- 项目靠 SQL 的 `ORDER BY id` 加稳定排序保证“减免相同按 ID”；本题的输入顺序不固定，需要自己比较 ID。
- 项目先排序、再在 `CalculateBestDiscount` 里剔除预算不够的；本题合在一个函数里，结果一样。

## 本地运行

```bash
go test -tags exercise ./exercises/16-promo-coupon/16.01-promo-engine/problem
```
