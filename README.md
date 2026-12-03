# sync-center

通用同步中心：服务端只保存不可变快照，冲突取舍与删除保护由客户端负责。完整设计见 [DESIGN.md](DESIGN.md)。

Go 实现，产物是单个静态二进制。HTTP 协议与 `../sync-center` 的 Python 原型一致；存储布局不同（Go 用 `namespaces/<ns>/*.jsonl`，Python 用 `sync.db`），两者不能指向同一份数据目录，混用会让垃圾回收删掉对侧仍在引用的 blob。

![Web UI](docs/ui.png)

## 构建

```bash
just build        # 构建前端，交叉编译 amd64 + arm64 到 .dist/
just check        # go vet + go test + 前端类型检查
```

二进制用 `CGO_ENABLED=0` 构建，`ldd` 显示 `not a dynamic executable`。

## 运行

```bash
mkdir -p .data
cp config.example.yaml .data/config.yaml   # 修改里面的 token
DATA_DIR=$PWD/.data PORT=18080 ./.dist/app-linux-amd64
```

启动前必须设置面板口令与就绪探针令牌，否则拒绝启动：

```bash
AUTH_TOKEN=<面板口令> READYZ_TOKEN=<就绪探针令牌>
```

`SESSION_SIGNING_KEY` 可选：留空时每次启动随机生成，重启会让已有会话失效。

访问 `/admin` 会跳转到 `/auth`，输入口令后建立 30 天会话。页面与错误消息支持中英文，由 `Accept-Language` 和浏览器的 `localStorage.lang` 决定。`/livez`、`/readyz` 供编排系统探测，`/readyz` 要求 `?token=` 等于 `READYZ_TOKEN`。

## 前端

面板是 Vue 3 + Vite + TypeScript，源码在 `frontend/`，产物落到 `frontend/dist` 并被 `go:embed` 编进二进制。

`/auth` 与 `/admin` 返回同一份入口，登录后原地切换到面板视图，不刷新页面。语言切换在右上角，界面词典是 `src/i18n/zh-cn.lang` 与 `src/i18n/en-us.lang`（JSON）；服务端的 `error.*` 文案放在 `i18n/` 下的同名两份文件里，随二进制一起嵌入。

## 配置

环境变量与 `config.yaml` 的语义见 DESIGN.md 第 10 节。配置里每个 token 形如 `"<token>:rw"` 或 `"<token>:r"`，决定 namespace 与读写权限。

token 主体为 16-128 位字母、数字或下划线，namespace 名称为 1-63 位字母、数字或横线；不满足时启动直接失败，不会带着宽松的配置跑起来。

面板默认与 `/v1` 共用监听；同时设置 `ADMIN_HOST` 与 `ADMIN_PORT` 时，页面、`/api/auth` 与 `/admin/api` 改到该地址单独监听，主监听只剩 `/livez`、`/readyz` 与 `/v1`，`/`、`/admin`、`/assets/*` 在主监听上返回 404。两个监听必须使用不同端口，同一个地址与端口会直接拒绝启动。

拆分后会话 cookie 只在面板监听上有效：两个端口属于不同 origin，主监听不接受面板会话，`/v1` 仍只认 namespace token。面板入口因此随拆分地址变化，`sync-center.container` 把 `8081` 发布到宿主机回环（`127.0.0.1:8081`），只能经 SSH 隧道或宿主机上的反向代理访问。

## 测试

服务启动后执行：

```bash
python3 ../sync-center/tests/smoke.py   # 默认连 127.0.0.1:18080
```

测试假设配置使用 `sync_default_rw_2026a:rw`、`sync_default_ro_2026a:r`（namespace `default`）与 `sync_work_rw_2026a:rw`（namespace `work`）。

## 客户端

客户端示例在 [scripts/sync-center.ps1](scripts/sync-center.ps1)（PowerShell 7+），把顶部的地址与 token 换成自己的即可；协议细节见 DESIGN.md 第 11 节。

## 垃圾回收

服务按 `GC_INTERVAL`（默认 86400 秒）自动回收，启动后先跑一次；设成 0 就只保留手动触发（手动触发要求设置 `GC_TOKEN`，两者都没配时只剩停服时的 `gc` 子命令，启动时会打一条 WARN）。清理期间请求会短暂排队，通常只有毫秒级。删除不再被任何存活快照引用、且超过一小时没有变动的 blob，以及残留的临时文件。

定时回收与接口触发只尝试获取写锁，不当场阻塞：已有请求持有读锁时跳过本轮，接口返回 423 `GC_RUNNING`，定时任务打一条 `garbage collection skipped` 的 WARN。`gc` 子命令则一直等到拿到写锁，适合停服维护。

回收跨 namespace，无法用 namespace token 授权，因此手动触发只认 `GC_TOKEN`。设了它才会开放接口，留空时该路径不存在。地址跟着面板监听走：共用监听时是 `8080`，拆分后是 `ADMIN_HOST:ADMIN_PORT`（Quadlet 部署按单元发布的是 `127.0.0.1:8081`）：

```bash
curl -X POST http://127.0.0.1:8080/admin/api/gc \
  -H "Authorization: Bearer $GC_TOKEN"
# {"removed":3,"durationMs":12}
```

回收正在进行时再调会返回 423，不会排队。停服维护时仍可用子命令，只需要 `DATA_DIR`：

```bash
DATA_DIR=$PWD/.data ./.dist/app-linux-amd64 gc
```

## 性能

本机 loopback + SSD，与 `../sync-center` 的 Python 原型跑同一套基准：

| 项目 | Python 原型 | Go |
| --- | --- | --- |
| 单请求延迟（metadata） | 2.6 ms | 0.4 ms |
| 4 KiB blob 串行上传 | 811 个/s | 2658 个/s |
| 50 MiB 上传 | 373 MiB/s | 560 MiB/s |
| 50 MiB 下载 | 245 MiB/s | 577 MiB/s |
| 4×50 MiB 并发下载 | 265 MiB/s | 804 MiB/s |
| 提交 1 万条 manifest | 0.10 s | 0.05 s |
| 提交 5 万条 manifest | 0.45 s | 0.22 s |

真实部署的瓶颈是网络带宽与客户端的哈希扫描，不是服务端。

## 内存

同一台机器、`.dist/app-linux-amd64`、默认 GOGC。每个场景开始前把 `/proc/<pid>/status` 的 `VmHWM` 重置为当前值，另以 5 ms 间隔采样 `VmRSS` 交叉验证。

| 场景 | RSS |
| --- | --- |
| 空载（数据目录 639 MB、5 个快照） | 28 MB，60 秒内不变 |
| 8 并发上传 50 MiB | 29 MB 峰值 |
| 4 并发下载 50 MiB | 31 MB 峰值 |
| 读取 12.7 MB 快照 | 28 MB 峰值，与空载相差不到 1 MB |
| 8 并发读取同一快照 | 31 MB 峰值 |
| 回收（2 万个 blob、11 万条 manifest 条目） | 50 MB 峰值，197 ms |
| 提交 10 万条 manifest | 66 MB 峰值，0.48 s |

传输和快照读取都是流式的，内存不随文件大小增长；启动不扫描数据目录，空载与盘上堆了多少快照无关。峰值几乎都出在提交：10 万条 manifest 要整个解析进内存，连续提交 5 次 RSS 稳定在 67-69 MB，不累积。

峰值之后 RSS 不会自行回落，要等下一次 GC（再次提交或一次回收）才降下来。回收同时只保留一个 manifest 的解析结果，加上所有被引用 blob 的摘要集合，被引用的 blob 越多，回收的峰值越高。

## 限制

- 单进程运行，租约保存在内存，重启后全部失效；
- 单个 blob 上限 256 MiB，单个 manifest 上限 10 万条；
- 没有 TLS 与限流，对外部署需要前置反向代理；
- 面板会话无状态，轮换 `SESSION_SIGNING_KEY` 会让所有人重新登录。
