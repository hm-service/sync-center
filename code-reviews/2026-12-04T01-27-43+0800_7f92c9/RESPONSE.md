# 评审回应

| 项 | 值 |
| --- | --- |
| 对应评审 | `code-reviews/2026-12-04T01-27-43+0800_7f92c9/REVIEW.md` |
| 被审对象 | `7f92c98`（`main`） |
| 回应时间 | 2026-12-04 02:05 +0800（Asia/Shanghai，UTC+8） |
| 修复者 | lead |

## 1. 逐条回应

| 编号 | 级别 | 结论 | 位置 / 做法 | 验证 |
| --- | --- | --- | --- | --- |
| F-C1 | P2 | 已修 | `core/snapshots.go`：`readManifest` 的坏行与 scanner 错误统一包成 `*DamagedError`；新增 `Snapshot.Check`，`serveSnapshot` 先校验再写状态码 | 探针 `scripts/core/probe-gc-damaged-body.sh`：`GET /v1/snapshots/1` 由「200 + 夹带坏行」变为 409；`POST /admin/api/gc` 由 500 变为 409；新增 `TestEachManifestReportsDamagedBody`、`TestCheckReportsDamagedBody` |
| F-A1 | P2 | 已修（部分） | `api/v1.go`、`api/router.go`、`api/admin.go`：恢复被压平的细分码 `BLOB_NOT_FOUND`、`SNAPSHOT_NOT_FOUND`、`TOKEN_INVALID`、`AUTH_REQUIRED`、`READYZ_TOKEN_INVALID`，使 code 与 i18n key 一一对应 | 全部测试通过；`grep` 核对每条 `fail` 的 key 与 code 语义一致 |
| F-A3 | P2 | 已修 | `api/auth.go`：先读请求体（15 s 读超时、8 KiB 上限）再取 `authGate`，槽位只覆盖 Argon2 校验 | `scripts/api/probe-login-gate.sh`：34 条慢请求体占位下，合法登录 `503 @10.01 s` → `200 @1.06 s` |
| F6 | P2 | 已修 | `api/auth.go`：坏 JSON 直接 400，不取槽位、不等待、不写登录日志；空口令仍走恒定等待（否则响应时间会成为「口令是否为空」的信道） | 8 路坏 JSON 由 `400@1.00–1.19 s` 变为 `400@0.0007 s`；日志中 0 条 `login`；空口令 `401@1.06 s`、错误口令 `401@1.15 s`、正确口令 `200@1.18 s` |
| F8 / F-C2 | P2 | 已修 | `app/gc.go`：`TryCollectGarbage` 改为 `gcMu.TryLock` + `Guard.TryLock`，拿不到即 `ran=false`；`CollectGarbage`（子命令）仍阻塞等待 | 新增 `app/gc_test.go` 两条用例；把实现退回 `Guard.Lock()` 后 `TestTryCollectGarbageSkipsWhenWriteLockHeld` 以「blocked instead of skipping」失败，恢复后通过 |
| F-A2 | P2 | 已修（文档） | `README.md`、`DESIGN.md` 第 10 节：写明两个监听属不同 origin、面板会话只在面板监听生效、主监听 `/v1` 只认 namespace token；`TestAdminSplit` 已覆盖两套路由表 | 文档与 `TestAdminSplit` 一致 |
| F-C3 | P2 | 已修 | `sync-center.container`：加 `PublishPort=127.0.0.1:8081:8081` 与 `ADMIN_HOST=0.0.0.0`、`ADMIN_PORT=8081`；`README.md` 的 GC 示例补地址随监听变化的说明 | `quadlet -dryrun` 生成 `--publish 127.0.0.1:8081:8081`，无告警 |
| F-C4 | P3 | 已修 | `core/config.go`：判据从「地址与端口都相同」改为「端口相同」 | `HOST=0.0.0.0` + `ADMIN_HOST=127.0.0.1` + 同端口、`::ffff:127.0.0.1` 同端口均在启动时报 `ADMIN_PORT must differ from PORT` |
| F-C5 | P3 | 已修 | `core/config.go`：先校验已给出的 `ADMIN_HOST` 再判成对 | `ADMIN_HOST=localhost` 漏 `ADMIN_PORT` 报 `ADMIN_HOST must be an IP address`；两者都缺才报 `must be set together` |
| F-A4 | P3 | 已修 | `api/auth.go`：`secureRequest` 仅在直连对端命中 `TRUSTED_PROXIES` 时采信 `X-Forwarded-Proto`；新增 `httpx.Trusted` | 编译与测试通过 |
| F-A5 | P3 | 已修 | `api/auth.go`：只记录登录失败（`login failed`），成功不再写日志 | 一次完整登录流程后日志只有 1 条失败记录 |
| F-A6 | P3 | 部分修复 | 保留两种包装，但把区别写进注释：`protected` = 闸门 + 读锁 + 会话（仅毫秒级元数据）；快照内容与 blob 下载必须走 `gate`+`requireSession`，否则又会让慢客户端拖住回收。上一轮 F2 的教训正是不能统一成一种 | 注释见 `api/router.go` `guarded`/`protected` |
| F-A7 | P3 | 已修 | `api/router.go`：`WWW-Authenticate` 移出 `fail`，只在 `requireSession` 设置 | `/readyz` 的 401 不再带该响应头 |
| F-A8 | P3 | 不改（改文档） | `mtime=0` 是合法的 Unix 时间戳，回填默认值反而会伪造时间；且 DESIGN 原文只说 `mode` 可省略，并未把 `mtime` 列为可省略 | `DESIGN.md` 第 3 节补「`mtime` 缺失时按 0 处理」 |
| F-A9 | P3 | 已修 | 新增 `api/export_test.go`：`testAuthToken`、`testGCToken`、`client` 与 `testConfig`/`newTestApp` 集中一处 | 编译通过，`router_test.go` 不再依赖 `auth_test.go` |
| F-A10 | P3 | 已修（文档） | `README.md`、`DESIGN.md`：写明拆分后主监听的 `/`、`/admin`、`/assets/*` 返回 404 | — |
| F7 | P3 | 已修（文档） | `DESIGN.md` 第 8 节：删去「提交不再依赖读锁」的暗示，改为「提交在 `Commit` 内持同一把写锁，因此与清理天然互斥」 | 与 `app/gc.go`、`core/snapshots.go` 一致 |
| F9 | P3 | 已修 | `main.go` 注释改为「自动与 HTTP 手动回收都没开」；`README.md` 补同一前提 | — |
| F-C6 | P3 | 已修 | `scripts/sync-center.ps1`：新增 `Get-ErrorCode`，423 只在 `LEASED` 时重试、409 只在 `CONFLICT` 时提示 head 变化 | `pwsh` 解析通过 |
| F-C7 | P3 | 已修 | `justfile`：新增 `race` recipe，`check` 依赖 `vet race` | `go test ./... -race` 通过 |

## 2. 遗留与说明

1. **F-A6 未统一为一种包装**，理由见上表：两条路径的锁语义不同是刻意的。若下一轮评审坚持统一，需要先解决「快照内容读取如何在不持读锁的前提下与回收互斥」。
2. **`ADMIN_PORT` 与 `PORT` 相同的判定已放宽到只看端口**。原先按地址比较，允许「`0.0.0.0:8081` 与 `127.0.0.1:8081`」通过校验，运行期才 bind 失败。
3. **Quadlet 单元现在固定开启面板拆分**（`ADMIN_HOST=0.0.0.0`、`ADMIN_PORT=8081`、`PublishPort=127.0.0.1:8081:8081`）。发布到回环意味着面板只能经 SSH 隧道或宿主机上的反向代理访问；若需要经 WireGuard 直连，把 `PublishPort` 改成 `10.8.0.2:8081:8081`。
4. **`PublishPort` 不接受 `host=` 修饰**。Quadlet 只认 `ip:hostPort:containerPort`，其余写法会原样进入 `podman run --publish` 并在运行期报 `invalid port number`，表现为 restart 循环。
5. **技能模板未同步**：`~/.dsh/skills/create-lite-go-web-app/assets/app-name.container` 保持无 `PublishPort`。面板拆分是部署决策，不宜写进通用模板。

## 3. 构建与测试

| 命令 | 结果 |
| --- | --- |
| `gofmt -l .` | 无输出 |
| `go vet ./...` | 通过 |
| `go test ./... -race -count=1` | 通过；23 个顶层测试，含新增 `TestEachManifestReportsDamagedBody`、`TestCheckReportsDamagedBody`、`TestTryCollectGarbageSkipsWhenWriteLockHeld`、`TestCollectGarbageWaitsForWriteLock` |
| `just check` | 通过（新增 `race` 依赖） |
| `quadlet -dryrun` | 生成 `--publish 127.0.0.1:8081:8081`，无告警 |
| `pwsh` 解析 `scripts/sync-center.ps1` | parse ok |

未自动验证：Quadlet 单元在真实主机上的发布与访问路径（需部署后才可确认）；`F-C2` 的「一次 hang 的回收占住后续全部回收」在改动后已由 `TryLock` 消除，但未在真实慢客户端场景下重跑端到端探针。
