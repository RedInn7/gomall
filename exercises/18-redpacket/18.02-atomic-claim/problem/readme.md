# 18.02：原子抢包与失败回补

## 题目背景

100 元红包拆成 30、50、20 元三份，Redis 里存着两样东西：

- `amounts`：还没被抢的一摞份额，`[3000, 5000, 2000]`，从头部拿；
- `claimed`：抢过的人的名单，`用户 ID -> "金额:抢到的时间"`。

用户 101 在 12:00:00 抢到 30 元，这一摞变成 `[5000, 2000]`，名单多一行 `101 -> 3000:1732449600`。接下来还要写数据库，钱才算到账。

这里有两类事故：

1. **抢的时候**：先查名单、再拿份额、再记名单，如果是三次独立操作，用户连点两下，两个请求都会查到“没领过”，各拿走一份。
2. **写数据库失败的时候**：报错不等于没提交。事务真没提交，这 30 元要放回去；如果已经提交、只是回包丢了，再放回去就会被第二个人领走，一份钱付两次。

## 题目描述

`claim.go` 里有三个函数要完成：

```go
func (p *Pool) Claim(userID uint, now int64) (int64, error)
func (p *Pool) Rollback(userID uint, amount int64)
func (s *Service) Claim(userID uint, now int64) (int64, error)
```

`Pool.Claim` 对应抢包 Lua，`Pool.Rollback` 对应回补 Lua，`Service.Claim` 是把 Redis 和数据库串起来的业务流程。`now` 是 unix 秒。

数据库由接口 `DB` 表示，测试会注入超时、断连等故障：

```go
type DB interface {
	ClaimTx(userID uint, amount int64) error
	GetClaim(userID uint) (amount int64, found bool, err error)
}
```

## 完成条件

### Pool.Claim

按下面的顺序判断，整个过程在同一次加锁里完成：

1. 名单上已有这个人，返回 `ErrRedPacketAlreadyTaken`，不再弹出份额。
2. 份额已经空了，返回 `ErrRedPacketDrained`，不能在名单上留下记录。
3. 从头部弹出一份，名单写成 `"金额:now"`，例如 `"3000:1732449600"`，返回金额。

顺序和真实脚本一致。红包抢空以后，领过的人再点看到的是“已领取过”，没领过的人才看到“已抢完”。出错时返回的金额是 0。

### Pool.Rollback

1. 名单上没有这个人，说明已经回补过（或从没领过），什么都不做。
2. 否则把 `amount` 放回 `amounts` **头部**，并删除名单上这个人。两件事一起做，之后他可以重新抢。
3. 同一次领取回补多少遍，都只还回一份。

`amount` 就是刚才 `Claim` 返回的金额，和脚本一样不再核对。

### Service.Claim

1. `Pool.Claim` 失败，直接返回它的错误，不碰数据库。
2. `ClaimTx` 成功，返回抢到的金额。
3. `ClaimTx` 报错，先调 `GetClaim` 查库，再按顺序判断：

| 顺序 | 情况 | 放回份额？ | 返回 |
| ---: | --- | --- | --- |
| 1 | 查库也报错，分不清提交没有 | 否，名单留给对账任务处理 | 0 和 `ClaimTx` 的错误 |
| 2 | 库里有这个人的记录 | 否 | **库里**的金额和 `nil` |
| 3 | `ClaimTx` 的错误是 `ErrRedPacketEnded` | 否，剩余金额已退给发包人 | 0 和 `ErrRedPacketEnded` |
| 4 | 确认没落库 | 是，调用 `Pool.Rollback` | 0 和 `ClaimTx` 的错误 |

第 2 种情况要返回库里的金额，不能返回刚弹出的金额。Redis 丢过名单时，101 可能又弹出一份 50 元，但数据库唯一索引会拦下这次写入，他实际到账的仍是之前那 30 元。

### 并发要求

- 64 人抢 10 份，正好 10 人成功；
- 同一个人并发抢 64 次，只成功一次，只少一份；
- 同一次领取并发回补 64 次，只还回一份；
- 64 人同时走完整流程，其中一部分事务失败、一部分提交结果未知，池子里的钱加库里已领的钱始终等于总额。

## 调用样例

```go
p := NewPool([]int64{3000, 5000, 2000})

amount, err := p.Claim(101, 1732449600)
// amount=3000，amounts=[5000 2000]，claimed[101]="3000:1732449600"

_, err = p.Claim(101, 1732449605)
// err == ErrRedPacketAlreadyTaken，amounts 不变

p.Rollback(101, 3000)
// amounts=[3000 5000 2000]，名单里没有 101

p.Rollback(101, 3000)
// 重复回补，什么都不变
```

## 约束与提示

- 查数据库时不要拿着 `Pool` 的锁。真实系统里 Redis 和 MySQL 是两次独立的网络调用。
- `Snapshot()` 已经写好，返回的是副本。
- 教学简化：没有实现 key 的过期时间；`:r` 抢占标记放到 18.03；真实代码还有一种错误 `errShareOverTotal`（份额超出总额，只撤名单、不放回金额），本题不涉及。

## 本地运行

```bash
go test -race -tags exercise ./exercises/18-redpacket/18.02-atomic-claim/problem
```
