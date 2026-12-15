# 代码实验使用说明

这组实验不需要启动 MySQL、Redis、RabbitMQ，也不需要先把 gomall 整个项目跑起来。每道题都把一个业务问题缩成了独立的 Go package，补完代码后直接运行单元测试即可。

## 讲解 slide

全部 33 道题的讲解在 [exercises-slides.pdf](./exercises-slides.pdf)：每题讲问题、思路、参考实现和容易写错的地方。上课播放用 [exercises-slides.html](./exercises-slides.html)，下载后用浏览器打开，按 → 逐步展开，按 F 全屏。开头两页是视频集号和练习的对照表。

## 目录怎么看

每道题都有两个目录：

```text
problem/     学生作答目录
solution/    参考实现
```

作答时只修改 `problem/` 里的 `.go` 文件。不要修改：

- `*_test.go`；
- 函数名、参数和返回值；
- 已经给出的类型、错误变量和 build tag；
- `solution/` 里的任何文件。

每道题的 `problem/readme.md` 会说明业务背景和完成条件。先读题，再打开同目录下的 `.go` 文件，找到 `TODO`：

```bash
rg -n "TODO" exercises/00-overview exercises/01-user-auth exercises/02-payment-up exercises/03-payment-down exercises/04-payment-clearing exercises/05-payment-settlement exercises/07-product-search exercises/08-product-search-hybrid exercises/09-cart-to-order exercises/12-inventory exercises/16-promo-coupon exercises/17-groupbuy exercises/18-redpacket
```

如果编辑器支持全局搜索，直接搜索 `TODO` 也可以。

## 怎么做一道题

以 `00.01-authoritative-order` 为例。

先运行一次测试，确认能看到尚未实现造成的失败：

```bash
go test -tags exercise ./exercises/00-overview/00.01-authoritative-order/problem
```

然后打开：

```text
exercises/00-overview/00.01-authoritative-order/problem/order.go
```

只补 `BuildOrder` 中的 `TODO`。写完后重复运行同一条测试命令。看到下面这种结果才算通过：

```text
ok  github.com/RedInn7/gomall/exercises/...
```

如果看到 `FAIL`，先看最上面的失败用例和 `want`：

```text
order = {...}, want {...}
```

左边是代码实际返回的结果，右边是测试要求的结果。请按 readme 中的规则实现，不要针对单个测试用例写死结果。

## 讲义 00：业务总览

### 00.01 服务端权威数据

文件：

```text
exercises/00-overview/00.01-authoritative-order/problem/order.go
```

需要补：

```go
func BuildOrder(...) (Order, error)
```

测试命令：

```bash
go test -tags exercise ./exercises/00-overview/00.01-authoritative-order/problem
```

实现要求：

- 用户身份取鉴权结果，不信请求里的 `UserID`；
- 价格和商家取服务端商品数据；
- 数量非法、商品不匹配、地址越权时返回对应错误。

### 00.02 两桶库存

文件：

```text
exercises/00-overview/00.02-inventory-buckets/problem/inventory.go
```

需要补：

```go
func (i *Inventory) Reserve(qty int) error
func (i *Inventory) Commit(qty int) error
func (i *Inventory) Release(qty int) error
```

测试命令：

```bash
go test -tags exercise ./exercises/00-overview/00.02-inventory-buckets/problem
```

实现要求：

- `Reserve` 把可售库存移到预留；
- `Commit` 把预留库存变成已售；
- `Release` 把预留库存退回可售；
- 失败操作不能改动任何一个库存桶。

### 00.03 Transactional Outbox

文件：

```text
exercises/00-overview/00.03-transactional-outbox/problem/outbox.go
```

需要补：

```go
func CreateOrder(db *DB, order Order, eventID string) error
```

测试命令：

```bash
go test -tags exercise ./exercises/00-overview/00.03-transactional-outbox/problem
```

实现要求：

- 订单与 `order.created` 事件写在同一个事务回调里；
- Outbox 写入失败时返回原始错误；
- 事务失败后不能留下只有订单、没有事件的半状态。

## 讲义 01：用户鉴权

### 01.01 双 Token 续期

文件：

```text
exercises/01-user-auth/01.01-dual-token/problem/token.go
```

需要补：

```go
func NextAction(...) Action
```

测试命令：

```bash
go test -tags exercise ./exercises/01-user-auth/01.01-dual-token/problem
```

实现要求：

- access 有效时返回 `PASS`；
- access 过期但 refresh 有效时返回 `REFRESH`；
- refresh 也过期时返回 `RELOGIN`；
- 当前时间等于到期时间时，token 已经过期。

### 01.02 RBAC 角色缓存

文件：

```text
exercises/01-user-auth/01.02-rbac-cache/problem/cache.go
```

需要补：

```go
func (c *RoleCache) Lookup(...) (string, error)
func (c *RoleCache) Invalidate(userID uint)
```

测试命令：

```bash
go test -tags exercise ./exercises/01-user-auth/01.02-rbac-cache/problem
```

实现要求：

- TTL 内直接返回缓存角色；
- 缓存到期后重新查询；
- 查询失败不能缓存空结果；
- 显式失效后，下一次查询必须立即回源。

### 01.03 Token Version 强制失效

文件：

```text
exercises/01-user-auth/01.03-token-version/problem/auth.go
```

需要补：

```go
func Authorize(...) error
```

测试命令：

```bash
go test -tags exercise ./exercises/01-user-auth/01.03-token-version/problem
```

实现要求：

- 拒绝签名错误和已过期 token；
- claims 中的用户必须与当前用户一致；
- 旧 token version 必须被拒绝；
- 权限判断使用用户当前角色，不信 token 里的旧角色。

## 讲义 02：支付（上）

### 02.01 固定账户加锁顺序

```bash
go test -tags exercise ./exercises/02-payment-up/02.01-ordered-account-locks/problem
```

### 02.02 复式资金流水

```bash
go test -tags exercise ./exercises/02-payment-up/02.02-double-entry-ledger/problem
```

### 02.03 原子完成支付

```bash
go test -tags exercise ./exercises/02-payment-up/02.03-payment-finalize/problem
```

## 讲义 03：支付（下）

### 03.01 支付票根状态机

```bash
go test -tags exercise ./exercises/03-payment-down/03.01-idempotency-state-machine/problem
```

### 03.02 先回放，再检查熔断

```bash
go test -tags exercise ./exercises/03-payment-down/03.02-replay-before-breaker/problem
```

### 03.03 支付对账扫描

```bash
go test -tags exercise ./exercises/03-payment-down/03.03-payment-reconciliation/problem
```

## 讲义 04：支付清算

### 04.01 清算复式记账

文件：

```text
exercises/04-payment-clearing/04.01-clearing-ledger/problem/clearing.go
```

需要补：

```go
func RecordClearedTx(...) error
```

测试命令：

```bash
go test -tags exercise ./exercises/04-payment-clearing/04.01-clearing-ledger/problem
```

实现要求：

- Wallet 借记买家钱包，Stripe/Web3 借记外部清算账户；
- 三种渠道统一贷记卖家托管账户，并保证借贷平衡；
- 正确处理普通价、促销最终价、币种和外部凭证标准化；
- 非法输入、重复订单和托管入账失败时不留下半成品；
- 通过题目列出的 16 个公开测试场景。

## 讲义 05：支付结算

这组题从“订单完成”开始，练习把托管资金安全地转入卖家钱包，并处理重复消息、写账失败、结算与退款并发，以及历史数据不一致。

### 05.01 结算状态守卫

```bash
go test -tags exercise ./exercises/05-payment-settlement/05.01-settlement-state-guard/problem
```

根据订单状态和资金状态判断执行结算、幂等跳过或返回错误。重点是不同终态同时出现时的判断优先级。

### 05.02 原子卖家结算

```bash
go test -tags exercise ./exercises/05-payment-settlement/05.02-atomic-seller-settlement/problem
```

在一次事务中更新卖家余额、写托管 debit、写卖家 credit，并推进清算状态。任何一个故障点都必须完整回滚。

### 05.03 并发幂等结算

```bash
go test -race -tags exercise ./exercises/05-payment-settlement/05.03-concurrent-idempotent-settlement/problem
```

处理大量重复完成事件，保证同一订单只放款一次；多个订单同时修改同一卖家余额时也不能丢失更新。

### 05.04 退款与结算竞争

```bash
go test -race -tags exercise ./exercises/05-payment-settlement/05.04-refund-settlement-race/problem
```

让结算和退款争夺同一笔托管款。最终只能有一个资金终态，失败的一方不得留下余额或单边流水。

### 05.05 结算对账

```bash
go test -tags exercise ./exercises/05-payment-settlement/05.05-settlement-reconciliation/problem
```

使用一次线性扫描找出清算单缺失、终态冲突、流水缺失、借贷不平和卖家余额链异常，并按订单号稳定输出。

## 讲义 07：商品搜索（上）

### 07.01 搜索查询计划

```bash
go test -tags exercise ./exercises/07-product-search/07.01-search-query-plan/problem
```

先从 `info / title / name` 中选择唯一关键词，再规范分页，并把类目与在售状态转换成顺序稳定的过滤条件。公开题面包含调用样例、边界规则和 12 个测试场景。

### 07.02 商品索引 Outbox

```bash
go test -tags exercise ./exercises/07-product-search/07.02-index-outbox/problem
```

在同一事务里更新商品并记录 `product.changed` 事件，同时处理事件重放、事件 ID 冲突、商品版本冲突和 Outbox 故障回滚。公开题面包含状态样例和 13 个测试场景。

## 讲义 08：商品搜索（下）

### 08.01 Hybrid Search 融合与 Top K

```bash
go test -tags exercise ./exercises/08-product-search-hybrid/08.01-hybrid-fusion/problem
```

实现两路召回的归一化、按商品 ID 融合、稳定排序与 Top K 截断；单路失败时降级，双路失败时返回错误。

## 讲义 09：购物车到订单

### 09.01 服务端权威结算

```bash
go test -tags exercise ./exercises/09-cart-to-order/09.01-authoritative-checkout/problem
```

只相信认证用户和服务端商品、地址数据，正确区分未找到与依赖查询失败，并防止金额溢出。

### 09.02 下单 Saga

```bash
go test -tags exercise ./exercises/09-cart-to-order/09.02-create-order-saga/problem
```

串联库存预占、订单与 Outbox 原子写入、幂等重放和失败补偿。

## 讲义 12：库存与防超卖

### 12.01 原子库存预占

```bash
go test -race -tags exercise ./exercises/12-inventory/12.01-atomic-reservation/problem
```

实现并发安全且幂等的 Reserve、Commit 和 Release，保证三桶库存非负且总量守恒。

## 讲义 16：营销补贴

### 16.01 满减引擎

```bash
go test -tags exercise ./exercises/16-promo-coupon/16.01-promo-engine/problem
```

按规则作用范围算 base，门槛和减免都用它；输出从大到小排好的全部候选，并处理溢出、折扣越界和跨天预算。

### 16.02 每日预算账本

```bash
go test -race -tags exercise ./exercises/16-promo-coupon/16.02-budget-ledger/problem
```

一次原子操作完成按天重置和扣减，抢光就降级到下一条规则或原价；关单按订单只退一次，只退回同一天。

### 16.03 优惠券核销与退券

```bash
go test -race -tags exercise ./exercises/16-promo-coupon/16.03-coupon-redeem/problem
```

按满减后的金额校验券门槛，一张券只用一次；同一订单重试结果相同，迟到的关单消息不会退掉别的订单的券。

## 讲义 17：拼团

### 17.01 抢最后一个名额

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.01-join-last-seat/problem
```

余位判断和加人数放在同一个原子操作里；重复参团、满员、过期各自返回正确的错误，满员后只成团一次。

### 17.02 成团清算

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.02-escrow-clearing/problem
```

成团后把拼团托管里的钱转到商户托管，订单改为待发货；重复触发不重复转，中途失败整体回滚。

### 17.03 超时散团退款

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.03-dissolve-refund/problem
```

关单和退款一起完成，消息重投不多退；成团和散团同时发生时只有一个结果，托管账户最终归零。

## 讲义 18：红包

### 18.01 二倍均值拆包

```bash
go test -tags exercise ./exercises/18-redpacket/18.01-split-amount/problem
```

把总额随机拆成 N 份，总和一分不差，每份至少 1 分。

### 18.02 原子抢包与失败回补

```bash
go test -race -tags exercise ./exercises/18-redpacket/18.02-atomic-claim/problem
```

去重、弹出一份、记名单一步完成；数据库报错后先查库，再决定这一份该不该放回去。

### 18.03 孤儿补领与过期退款

```bash
go test -race -tags exercise ./exercises/18-redpacket/18.03-orphan-repair/problem
```

找回抢到却没到账的钱；过期时先补领、再按数据库退剩余，任何时候总额都守恒。

## 一次运行全部题目

命令说明与评分模式见 [自动评分说明](./AUTOGRADING.md)。

完成单题后，可以一次运行全部学生测试：

```bash
./scripts/grade-exercises.sh student
```

所有 package 都显示 `ok` 才算完成。

如果想确认 Go 文件能否编译，但暂时不运行测试：

```bash
./scripts/grade-exercises.sh compile
```

## 提交前检查

- 当前要求提交的 `problem` package 全部测试通过；
- 没有修改任何 `*_test.go`；
- 没有删除 `//go:build exercise`；
- 没有从 `solution/` 直接复制整份文件；
- 每个错误分支都返回题目给出的错误变量；
- 代码已经执行 `gofmt`。

格式化学生代码：

```bash
gofmt -w exercises/*/*/problem/*.go
```

实现还需要处理负数和到期边界、失败回滚、缓存隔离、渠道与余额约束、重复清算及借贷平衡等情况。
