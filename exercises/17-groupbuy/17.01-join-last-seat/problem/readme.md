# 17.01：并发抢最后一个名额

## 题目背景

一个 3 人团已经有 2 个人，小王和小李同时点“参团”。两个请求都先读到“当前 2 人，目标 3 人”，都认为还有位置，然后各自把人数加一。结果 3 人团进了 4 个人，两个人都收到“参团成功”。

另一种情况是同一个人点了两次：小王先在手机上点，觉得没反应，又在电脑浏览器上点。两个请求都查到“小王还不在团里”，于是他占了两个名额。

这两个问题的原因相同：判断和写入之间有空隙，空隙里别人可以改数据。解决办法是把判断和写入放进同一个原子操作。

名额抢失败之后还有一件事：给用户看的提示要准确。小王两次点击抢的正好是最后一个名额时，第二次会看到“人数已满”。如果直接这样告诉他，他会以为自己没进团，其实他第一次就进去了。所以失败之后要先查他在不在团里。

## 题目描述

完成下面四个函数：

```go
func CheckBeforeJoin(g Group, joined bool, now time.Time) error
func (s *Store) JoinAtomic(groupID, userID uint) (orderID uint, currentCount int, err error)
func ExplainJoinFailure(g Group, joined bool, now time.Time) error
func (s *Store) Join(groupID, userID uint) (JoinResult, error)
```

一次参团的顺序：

```text
load 读团 ──> CheckBeforeJoin ──> JoinAtomic ──成功──> 人数达到目标？──是──> MarkGroupSuccess
                   │                  │                    │
                 返回错误            失败                   否，直接返回
                                      │
                              重新 load ──> ExplainJoinFailure
```

## 已有接口与数据

- `Store.load(groupID, userID)`：普通读，返回这一刻的团副本、该用户是否已在团里、团是否存在。**它返回之后，团随时可能被别人改掉**，所以它的结果只能用来提示，不能用来保证不超员。
- `Store.MarkGroupSuccess(groupID)`：题目已实现。团满员且仍是 `open` 时改成 `success`；没抢到状态也返回 `nil`。
- `Store.hasMember(groupID, userID)`：查成员，要求调用方已经持有 `s.mu`。
- `Store.now()`：取当前时间。不要直接用 `time.Now()`，测试会拨动时钟。
- `load` 和 `MarkGroupSuccess` 自己会加锁，持有 `s.mu` 时调用它们会死锁。

`JoinAtomic` 只返回两种原始错误，它们不能直接返回给用户：

| 原始错误 | 含义 |
| --- | --- |
| `ErrNoRowsAffected` | 条件更新影响 0 行：团不存在、不是 `open`、已满、已过期，至少有一条 |
| `ErrUniqueViolation` | 撞上成员表唯一索引 `(group_id, user_id)` |

`Join` 返回给用户的业务错误：

| 错误 | gomall 业务码 | 含义 |
| --- | --- | --- |
| `ErrGroupNotFound` | 81005 | 团不存在 |
| `ErrGroupClosed` | 81004 | 团已成团，或已被人工关闭 |
| `ErrGroupExpired` | 81002 | 已散团，或已到截止时间 |
| `ErrGroupFull` | 81001 | 人数已满 |
| `ErrDuplicateJoin` | 81003 | 用户已在团里 |

## 完成条件

### CheckBeforeJoin：参团前的顺序

按下面的顺序判断，命中就返回：

1. 状态是 `success` 或 `closed`：`ErrGroupClosed`。
2. 状态是 `expired`：`ErrGroupExpired`。
3. `now` 大于或**等于** `ExpireAt`：`ErrGroupExpired`。
4. `CurrentCount >= TargetCount`：`ErrGroupFull`。
5. 用户已在团里：`ErrDuplicateJoin`。
6. 都没命中：返回 `nil`。

重复参团排在最后，所以团已经成团之后，团里的成员再点一次，得到的是 `ErrGroupClosed`。

### JoinAtomic：唯一能决定谁进团的地方

1. 整个过程持有 `s.mu`，中途不能放锁。
2. 先看四个条件：团存在、状态是 `open`、`CurrentCount < TargetCount`、`ExpireAt` 晚于当前时间。任何一个不成立都返回 `ErrNoRowsAffected`。
3. 再看唯一索引：用户已在团里返回 `ErrUniqueViolation`。满员和重复同时成立时，先命中第 2 步。
4. 都通过后，人数加一、`nextOrder` 加一作为新订单号、追加一行成员，返回订单号和加入后的人数。
5. 失败时人数和成员都不能变。

### ExplainJoinFailure：抢失败后的顺序

1. 用户已在团里：`ErrDuplicateJoin`。**这一条排在最前面，和参团前不同。**
2. 状态是 `success` 或 `closed`：`ErrGroupClosed`。
3. 状态是 `expired`：`ErrGroupExpired`。
4. `now` 大于或等于 `ExpireAt`：`ErrGroupExpired`。
5. 其余情况：`ErrGroupFull`。重读时看不出原因也返回它，不能返回 `nil`。

### Join：把四步串起来

1. 团不存在返回 `ErrGroupNotFound`。任何失败都返回空的 `JoinResult{}`。
2. `JoinAtomic` 失败后必须重新 `load` 一次，不能拿进来时读到的旧团去解释。
3. 本次加入后的人数达到目标，就由**这一次请求**调用一次 `MarkGroupSuccess`。其他人不调用。
4. `MarkGroupSuccess` 报错时，参团仍然成功，返回 `IsSuccess=false`。团停在“满员且 open”，真实项目由定时任务补成团。
5. `MarkGroupSuccess` 没报错时，再 `load` 一次，状态是 `success` 才返回 `IsSuccess=true`。因为满员的同时运营可能刚好关了团，这时它也返回 `nil`。

### 并发要求

- 64 个不同用户同时看到还剩 1 个名额，只能成功 1 个，其余返回 `ErrGroupFull` 或 `ErrGroupClosed`。
- 同一个用户并发点 64 次，只能成功 1 次。64 次都已通过预检时，其余都返回 `ErrDuplicateJoin`，抢的是最后一个名额时也一样；成团之后才读到团的点击，仍按预检返回 `ErrGroupClosed`。
- 多人同时参团时，每个人拿到的 `CurrentCount` 互不相同，`MarkGroupSuccess` 只被调用 1 次。

## 调用样例

```go
// 2 人团，用户 11 已在团里
s.Join(1, 12)  // CurrentCount=2, TargetCount=2, IsSuccess=true；团变成 success
s.Join(1, 13)  // ErrGroupClosed：团已经结束
s.Join(1, 12)  // ErrGroupClosed：预检先看团状态，不是 ErrDuplicateJoin
s.Join(404, 12) // ErrGroupNotFound
```

用户 12 在手机和浏览器同时点，两次都通过了预检：

```text
手机：  JoinAtomic 成功，人数 1 -> 2，团满
浏览器：JoinAtomic 返回 ErrNoRowsAffected
        重新 load：用户 12 已在团里 -> ErrDuplicateJoin
```

## 和真实代码的对应

| 本题 | 真实代码 |
| --- | --- |
| `CheckBeforeJoin` | `internal/groupbuy/service.go` 的 `JoinGroup` 进事务前的校验 |
| `JoinAtomic` | `internal/groupbuy/repo.go` 的 `JoinGroupAtomic`：条件 UPDATE 加唯一索引 |
| `ExplainJoinFailure` | `JoinGroup` 事务失败后的重查 |

本题做了这些简化：

- 用一把互斥锁代替 MySQL 行锁和唯一索引。
- 省略地址校验、支付密码、库存预占、扣款和 outbox。真实代码里订单、名额、成员、扣款在同一个事务里，成员写失败会把名额一起回滚。
- 真实的 `JoinGroupAtomic` 影响 0 行时直接返回 `ErrGroupbuyFull`，再由 service 判断具体原因。本题给它单独起名 `ErrNoRowsAffected`，避免和“真的满员”混淆。

## 本地运行

```bash
go test -race -tags exercise ./exercises/17-groupbuy/17.01-join-last-seat/problem
```

测试长时间没有输出，多半是持锁时又调用了 `load` 或 `MarkGroupSuccess`。
