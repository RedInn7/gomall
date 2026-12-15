# 讲义 18：红包

发包时先把总额拆成若干份放进 Redis，抢包时弹出一份、记一笔名单，然后才写数据库入账。Redis 先扣、数据库后记，中间任何一步出错，都可能有一份钱卡在半空。

这组练习按一份红包的一生来写：先拆出来，再抢走和回补，最后找回孤儿份额、退掉没人领的钱。全部是内存模型，不需要连接 MySQL 或 Redis。对应讲义是 [18-redpacket.md](../../docs/lecture/18-redpacket.md)，讲义末尾的两道开放设计题照旧，和这里的编程题互不影响。

| 作业 | 主要问题 | 题目 |
| --- | --- | --- |
| 18.01 二倍均值拆包 | 怎样随机拆成 N 份，又保证总和一分不差、每份至少 1 分 | [查看题目](./18.01-split-amount/problem/readme.md) |
| 18.02 原子抢包与回补 | 抢包怎样不重复不超发；数据库报错后这一份该不该放回去 | [查看题目](./18.02-atomic-claim/problem/readme.md) |
| 18.03 孤儿补领与过期退款 | 抢到却没到账的钱怎样找回来；过期时先补谁、再退多少 | [查看题目](./18.03-orphan-repair/problem/readme.md) |

运行学生版本，18.02 和 18.03 需要通过竞态检测：

```bash
go test -tags exercise ./exercises/18-redpacket/18.01-split-amount/problem
go test -race -tags exercise ./exercises/18-redpacket/18.02-atomic-claim/problem ./exercises/18-redpacket/18.03-orphan-repair/problem
```

维护参考实现时运行：

```bash
go test -race -tags exercise ./exercises/18-redpacket/.../solution
```

每题只修改 `problem` 目录中带 TODO 的实现文件，不要修改测试、函数签名和错误变量。
