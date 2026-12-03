# 代码审查记录

| 项 | 值 |
| --- | --- |
| 审查对象 | `7f92c98dac9c2aa3bf285aedea5f514f0faec7e2`（短 SHA `7f92c98`） |
| 分支 | `main` |
| 审查时间 | 2026-12-04 01:27:43 +0800（Asia/Shanghai，UTC+8） |
| 审查目录 | `code-reviews/2026-12-04T01-27-43+0800_7f92c9/` |
| 上一轮审查 | `code-reviews/2026-11-12T20-40-23+0800_c7f31d/`（提交 `c7f31d3`） |
| 评审分工 | rev-prev（上轮修复复核）、rev-core（core/配置/部署）、rev-api（HTTP API 层）；**前端不在本次范围内** |
| 审查范围 | `git diff c7f31d3..7f92c98`，覆盖除 `frontend/` 外的全部改动 + 全项目扫描 |
| 开始审查时工作区 | `git status --porcelain` 为空 |
| 结束审查时工作区 | 仅新增未跟踪目录 `code-reviews/2026-12-04T01-27-43+0800_7f92c9/`；生产与测试代码未改动，未提交 |

本轮提交（`git log c7f31d3..HEAD --oneline`，共 10 个）：

```
7f92c98 镜像去掉 curl，健康检查改用 busybox wget
8b30928 错误码改为大写加下划线
1dc7f90 错误体改为 code/detail
2043391 pnpm 升到 12.21.0
279d223 部署描述换成 Quadlet，删掉 k8s 清单并更新工具链
78b5e4b 修面板文件树缩进（前端，不在本次范围）
b2a0846 示例客户端脚本放进 scripts/
ccebd4a README 补内存占用实测
6b3fc28 DESIGN 调整章节顺序
e40c8b2 评审 c7f31d：上一轮 5 条 findings 的修复
```

## 1. 审查范围

| 范围 | 内容 |
| --- | --- |
| 重点 diff | `git diff c7f31d3..7f92c98 -- core/ main.go i18n/ httpx/ api/ app/ scripts/ Dockerfile sync-center.container .github/` |
| 全量阅读 | `core/*.go`、`main.go`、`web.go`、`app/*.go`、`api/*.go`、`i18n/*`、`httpx/*`、`justfile`、`Dockerfile`、`sync-center.container`、CI workflow |
| 基准文档 | `DESIGN.md`、`README.md` |
| **不审查** | `frontend/`（按指示跳过） |
| 上一轮结论 | `code-reviews/2026-11-12T20-40-23+0800_c7f31d/{REVIEW,RESPONSE}.md` |

## 2. 结论概览

| 编号 | 级别 | 摘要 | 来源 |
| --- | --- | --- | --- |
| F-C1 | P2 | 正文损坏的快照让回收整体失败（500），不被识别为 `DAMAGED_SNAPSHOT`；同种损坏在读取时原样混进 JSON | core |
| F-A1 | P2 | 错误码大写化折叠同状态码下的细分 code；错误体键改名无兼容窗口 | api |
| F-A3 | P2 | `authGate` 在读 body 前获取，慢速请求体可占满 32 槽位 | api |
| F6 | P2 | 登录坏 JSON 占满 1s 与槽位，且 400 也写 `login success=false` | prev |
| F8 / F-C2 | P2 | 回收写锁等待不覆盖 flock 等待：`gcMu` 已持有、`ran` 仍为假，进程内清理被静默跳过；一次 hang 的回收可无限期占住后续全部回收 | prev + core |
| F-A2 | P2 | 独立监听拆分后 `/api/auth` 移出主监听，面板会话在主监听 401 | api |
| F-C3 | P2 | `ADMIN_HOST`/`ADMIN_PORT` 与 Quadlet 部署不匹配：manifest 无 `PublishPort`、无 `ADMIN_*`，README 的 GC 示例地址会 404 | core |
| F-C4 | P3 | 「ADMIN 不能与 HOST:PORT 相同」只比字符串，同 socket 运行期才失败 | core |
| F-C5 | P3 | adminEnv 先判成对再判 IP，报错指错方向 | core |
| F-A4 | P3 | `Secure` cookie 只信 `X-Forwarded-Proto`，不查 `TRUSTED_PROXIES` | api |
| F-A5 | P3 | 登录日志按 `client_ip` 聚合 | api |
| F-A6 | P3 | 面板路由两套包装 | api |
| F-A7 | P3 | `/readyz` 的 401 也带 `WWW-Authenticate: Bearer` | api |
| F-A8 | P3 | `Normalize` 保留 `mtime=0`，与 DESIGN 不符 | api |
| F-A9 | P3 | 测试文件间隐式共享包级变量 | api |
| F-A10 | P3 | 路由边界静默变化未在文档记录 | api |
| F7 | P3 | 回应记录与 DESIGN 称「提交不再依赖读锁」，实际 `Commit` 仍持 `Guard` 写锁 | prev |
| F9 | P3 | 启动 WARN 的注释/README 前提不成立（子命令恒可用） | prev |
| F-C6 | P3 | 示例客户端只按状态码提示，结合错误码折叠会误导 | core |
| F-C7 | P3 | `just check`/CI 不带 `-race` | core |

## 3. 上一轮修复复核

| 上轮 # | 结论 | 关键证据 | 残留 / 新问题 |
| --- | --- | --- | --- |
| F1 [P2] 登录取两次 authGate | **接受** | [api/router.go:122](../../api/router.go#L122) 只注册 `http.HandlerFunc(s.login)`，内外两层只剩一层；`authSlots=2` 改为 `MaxAuth`（默认 32，[api/router.go:45](../../api/router.go#L45)）。实测 2/5/8 路并发登录全 200 @1.03–1.18 s，3 路错误口令全 401 无 503 | 坏请求体仍占满 1 s 与槽位、并写 `login success=false` → F6 |
| F2 [P2] 读锁罩住响应流与请求体 | **接受** | 暂停读锁只剩租约三个接口、`GET /v1/snapshots`、`/v1/metadata` 与面板两个列表闭包（[api/router.go:86-110](../../api/router.go#L86-L110)、[127-128](../../api/router.go#L127-L128)）；快照内容、提交、blob 传输只过闸门。实测 11.87 MB 快照 20 KB/s 慢读期间 `gc=200 @0.13 s`、`metadata=0.0009 s`（上轮 8 s/5 s 超时） | 回收写锁仍阻塞在 `flock` 上、无上界 → F8；文档语义需补 → F7 |
| F3 [P2] blob 校验在共享 flock 之外 | **部分修复** | `Commit` 增加 `verify` 回调，在共享锁内、parent 校验之后、写临时文件之前执行（[core/snapshots.go:267-272](../../core/snapshots.go#L267-L272)、[api/v1.go:307](../../api/v1.go#L307)）；实测外部独占锁 + unlink 后提交 `422 MISSING_BLOB`。**但缺口未闭合**：进程内清理的 `Guard.TryLock()` 失败即静默返回 `ran=false`/503，使共享 `flock` 不构成互斥（[app/gc.go:28-31](../../app/gc.go#L28-L31)、[main.go:135-138](../../main.go#L135-L138)）→ F8；在线 `gc` 子命令与双进程仍未拦截 → 待确认 3/4 |  |
| F4 [P3] 损坏快照回收只回 internal | **接受** | `EachManifest` 返回 `*core.DamagedError`（[core/snapshots.go:397](../../core/snapshots.go#L397)），`collectGarbage` 映射 `409 DAMAGED_SNAPSHOT` + 文件名（[api/admin.go:110-116](../../api/admin.go#L110-L116)），中英双语实测一致；子命令仍 exit 1 | 损坏文件仍不可见、无放行开关、全局拒绝回收（上轮建议 ②③ 未做，属未决产品项） |
| F5 [P3] GC 全关无告警 | **接受** | [main.go:56-59](../../main.go#L56-L59) 打 WARN；实测 `GC_INTERVAL=0` 且无 `GC_TOKEN` 时 `garbage collection is disabled` 与 `gc api disabled` 同时出现，`/admin/api/gc` 404；只配 `GC_TOKEN` 时 200；只开定时器时无 WARN | 无 |

## 4. Findings

### [P2][F-C1] 正文损坏的快照让回收整体失败（500），且不会被识别为 `DAMAGED_SNAPSHOT`

- 位置：[core/snapshots.go:412-430](../../core/snapshots.go#L412-L430)（`readManifest`）、[core/snapshots.go:391-398](../../core/snapshots.go#L391-L398)（`EachManifest`）、[core/snapshots.go:218-228](../../core/snapshots.go#L218-L228)（`WriteJSON`）。
- 触发条件：快照文件首行合法、后续某行不可解析。
- 实际结果（`scripts/core/probe-gc-damaged-body.sh`）：
  1. `GET /v1/snapshots/1` → 200，响应体把坏行原样拼进 JSON，整体不合法；
  2. `POST /admin/api/gc` → `500 INTERNAL`（首行损坏时却是 409 + 文件名）；
  3. `gc` 子命令 exit 1。
- 根因：`List` 只读首行，`EachManifest` 只看 `List` 报出的 damaged；`readManifest` 的坏行错误未包装成 `*DamagedError`，且 `WriteJSON` 逐行直写不做校验。
- 建议：`readManifest` 与 `WriteJSON` 的坏行错误统一包装为 `*DamagedError`；读取侧遇到坏行应答 5xx/409 而不是输出半个 JSON。

### [P2][F-A1] 错误码大写化把同状态码下的细分 code 折叠，错误体键改名亦无兼容窗口

- 位置：[api/v1.go](../../api/v1.go)、[api/router.go](../../api/router.go)、[httpx/httpx.go](../../httpx/httpx.go)。
- 事实：大写化后 401 全部落到 `UNAUTHORIZED`，`/v1` 的 404 全部落到 `NOT_FOUND`；admin 侧仍保留 `BLOB_NOT_FOUND`。DESIGN 把错误码定位为「供客户端分支」，细分信息丢失后客户端只能靠状态码判断。
- 实测（`scripts/api/probe-error-contract.sh`）：`/v1/snapshots` 与 `/v1/blobs/xxx` 的 404 均为同一 `NOT_FOUND`。
- 叠加：错误体键由 `error`/`message` 改为 `code`/`detail`，旧客户端读不到字段即静默降级为空提示。
- 建议：需要客户端分支处保留独立码（`SNAPSHOT_NOT_FOUND`、`TOKEN_INVALID`、`AUTH_REQUIRED` 等）；键改名在 README/DESIGN 显式声明为破坏性变更。

### [P2][F-A3] `authGate` 在读取请求体之前获取，慢速请求体可占满全部登录槽位

- 位置：[api/auth.go:26-46](../../api/auth.go#L26-L46)。
- 事实：先取槽位，再 `SetReadDeadline(15s)` 读 body。34 条连接各发 1 字节即占满默认 32 槽位，合法登录在 `gateWait` 后拿到 503。
- 实测（`scripts/api/probe-login-gate.sh`）：34 路半开请求体下正常登录 `503 @10.01s`。
- 注：`e40c8b2` 把槽位 2→32，放大了该面。
- 建议：先读 body 再取槽位，槽位只覆盖 argon2 校验。

### [P2][F6] 登录坏 JSON 仍占满 1 秒与槽位，且 400 也写 `login success=false`

- 位置：[api/auth.go:33-51](../../api/auth.go#L33-L51)。
- 事实：`decodeErr != nil` 时 `valid=false`，随后照常取槽位 → `waitVerification` → 400；日志行在 400 分支之前无条件执行，任何 JSON 语法错误都会留下 `"success":false`，与口令错误在日志上不可区分。
- 实测：8 路并发 `not-json` 全部 `400@1.00–1.19s`；18 条 `login` 记录中 16 条对应 `status:400`。
- 建议：解码失败直接 400 返回；日志只在真正校验过口令时写。

### [P2][F8 / F-C2] 回收写锁等待不覆盖 flock 等待，进程内清理被静默跳过

- 位置：[app/gc.go:27-36](../../app/gc.go#L27-L36)、[core/snapshots.go:239-248](../../core/snapshots.go#L239-L248)、[core/snapshots.go:81-83](../../core/snapshots.go#L81-L83)、[main.go:130-138](../../main.go#L130-L138)、[api/admin.go:117-122](../../api/admin.go#L117-L122)。
- 事实链：`TryCollectGarbage` 先 `gcMu.TryLock()` 成功，再阻塞于 `Guard.Lock()` 与 `LockAll()`（均无超时）。提交全程持 `Guard` 写锁与共享 flock，因此只要有一个请求持读锁不释放（例如 `/v1/lease` 发完请求头就不发字节、无读写超时），回收永远卡在 `Guard.Lock()`；期间 `POST /admin/api/gc` 与定时器一律拿到 `ran=false` → 423 `GC_RUNNING` 或静默跳过。
- 实际结果：一次 hang 的回收即可无限期占住后续所有回收；运维看到「回收进行中」，实际什么都没做。
- 与上轮 F3 的关系：`e40c8b2` 的「已靠 flock 保证互斥」在该路径下不成立。
- 建议：先 `LockAll` 再 `Guard.Lock()`（顺序与 `Commit` 一致）；给 `gcMu` 的等待设上界并在 `!ran` 处打 WARN；`probe-guard-stall.sh` 可作为回归用例。

### [P2][F-A2] 独立监听拆分后 `/api/auth` 随面板移出主监听，面板会话在主监听不可用

- 位置：[api/router.go](../../api/router.go)、[api/auth.go:67-75](../../api/auth.go#L67-L75)。
- 事实：启用拆分后主监听只留 `/livez`、`/readyz`、`/v1`；`/api/auth`、`/admin/api/*` 与页面迁到管理监听。cookie 未设 `Domain`，两端口属不同 origin，管理监听登录后主监听的会话态接口仍 401。
- 实际结果：README/DESIGN 未说明该迁移；`TestAdminSplit` 只断言路由表。
- 建议：在 README 写明面板会话只服务面板。

### [P2][F-C3] `ADMIN_HOST`/`ADMIN_PORT` 与 Quadlet 部署不匹配

- 位置：[sync-center.container](../../sync-center.container)、[README.md:71](../../README.md#L71)。
- 事实：开独立监听后主监听上 `/auth`、`/admin`、`/api/auth`、`/admin/api/*` 全 404；`sync-center.container` 既无 `PublishPort` 也无 `ADMIN_*`；README 的 GC 示例仍指向 `127.0.0.1:8080/admin/api/gc`，届时 404。
- 建议：若要支持该形态，manifest 需加 `PublishPort=8081` 与对应环境变量；否则在 README 说明面板入口随拆分改变。

### [P3][F7] 回应记录与 DESIGN 称「提交不再依赖读锁」，实际 `Commit` 仍持 `Guard` 写锁

- 位置：[app/gc.go:21-23,32-33](../../app/gc.go#L21-L33)、[DESIGN.md:216](../../DESIGN.md#L216)、[RESPONSE.md:19](../2026-11-12T20-40-23+0800_c7f31d/RESPONSE.md#L19)。
- 事实：`Commit` 全程在 `d.Guard.Lock()` 内，提交随之持写锁；回应记录「提交与回收的互斥改由共享 flock 保证，不再依赖请求读锁」与实现不符。
- 建议：修掉 F8 后同步 DESIGN 与回应措辞。

### [P3][F-C4] 「ADMIN 不能与 HOST:PORT 相同」只比较字符串

- 位置：[core/config.go:80-82](../../core/config.go#L80-L82)。
- 事实：`HOST=0.0.0.0` + `ADMIN_HOST=127.0.0.1` 同端口、`ADMIN_HOST=::ffff:127.0.0.1` 同端口都能通过校验，运行期 bind 失败，先打印 `server started` 再 exit 1。
- 建议：用 `netip.Addr` 归一化后比较，并把「同端口即冲突」纳入校验（不依赖地址是否字面相同）。

### [P3][F-C5] `adminEnv` 先判成对再判 IP，报错指错方向

- 位置：[core/config.go:150-155](../../core/config.go#L150-L155)。
- 事实：`ADMIN_HOST=localhost` 漏 `ADMIN_PORT` 时报「must be set together」而非「must be an IP address」。
- 建议：先校验已给出的值再判成对。

### [P3][F-A4] `Secure` cookie 只信 `X-Forwarded-Proto`

- 位置：[api/auth.go:87-89](../../api/auth.go#L87-L89)。
- 事实：直连客户端伪造 `X-Forwarded-Proto: https` 即可让服务下发 `Secure` cookie；另一面是直连 HTTP 上面板无法登录。
- 建议：仅在远端 IP 命中 `TRUSTED_PROXIES` 时采信该请求头。

### [P3][F-A5] 登录日志按 `client_ip` 聚合

- 位置：[api/auth.go:51](../../api/auth.go#L51)。
- 建议：仅记录失败，或降为 DEBUG。

### [P3][F-A6] 面板路由存在两套包装

- 位置：[api/router.go](../../api/router.go)。
- 事实：同一层级既有 `protected(...)` 也有 `gate(requireSession(...))`，新增路由易选错并退回上轮 F2。
- 建议：统一为一种包装。

### [P3][F-A7] `/readyz` 的 401 也带 `WWW-Authenticate: Bearer`

- 位置：`fail` 实现。
- 建议：仅在真正的 Bearer 鉴权路径上设置该响应头。

### [P3][F-A8] `Normalize` 保留 `mtime=0`

- 位置：[core/snapshots.go](../../core/snapshots.go)。
- 事实：DESIGN 把 mtime 列为可省略，但只回填 `mode`；提交 `mtime=0` 后快照返回 `mtime:0`。
- 建议：回填默认值，或在 DESIGN 写明「省略即视为 0」。

### [P3][F-A9] 测试文件间隐式共享包级变量

- 位置：[api/router_test.go:47](../../api/router_test.go#L47)。
- 建议：共享 helper 提到显式位置。

### [P3][F-A10] 路由边界静默变化

- 位置：[api/router.go](../../api/router.go)。
- 事实：主监听上 `/`、`/admin`、`/assets/*` 在启用拆分后由 302→/auth 变为 404。
- 建议：README 路由小节补一行。

### [P3][F9] 启动 WARN 的注释与 README 措辞前提不成立

- 位置：[main.go:56-59](../../main.go#L56-L59)、[README.md:62](../../README.md#L62)。
- 事实：注释写「两条回收路径都关掉了」，实际只判 `GC_INTERVAL==0 && !GCEnabled()`；`gc` 子命令恒可用。
- 建议：改为「自动与 HTTP 手动回收均未启用」。

### [P3][F-C6] 示例客户端只按状态码提示

- 位置：[scripts/sync-center.ps1](../../scripts/sync-center.ps1)。
- 事实：409 同时是 `CONFLICT` 与 `DAMAGED_SNAPSHOT`，423 同时是 `LEASED`/`LEASE_NOT_FOUND`/`GC_RUNNING`，只按状态码提示会误导。
- 建议：改为读 `detail`/`code` 输出。

### [P3][F-C7] `just check` 与 CI 都不跑 `-race`

- 位置：[justfile](../../justfile)、[.github/workflows/build-and-push-docker-image.yml](../../.github/workflows/build-and-push-docker-image.yml)。
- 建议：把 `-race` 纳入 `just check` 或 CI。

## 5. 实际执行的构建与测试

| 命令 | 结果 |
| --- | --- |
| `go version` | go1.27.4 linux/amd64 |
| `go vet ./...` | 通过（exit 0） |
| `gofmt -l .` | 无输出 |
| `PATH=/opt/workbench/app/pnpm:$PATH go test ./... -race -count=1` | 通过：`core` ok 1.719s、`api` ok 2.518s，其余包无测试（exit 0） |
| `pnpm typecheck`（`frontend/`） | 通过（exit 0） |
| `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-w -s" -trimpath` | 通过；`file` 显示 `ELF 64-bit LSB executable, ARM aarch64, statically linked`，`ldd` 报 `not a dynamic executable` |
| `bash code-reviews/2026-12-04T01-27-43+0800_7f92c9/scripts/core/run-all.sh` | 12 个 shell 探针 + 1 个 podman 探针全部执行完成（exit 0），输出见各 finding |
| i18n 对齐检查 | 代码里用到的 29 个 `error.*` key 在 `zh-cn.lang` 与 `en-us.lang` 中都存在，两份文件 key 集合完全一致（`diff` 无输出） |

### 未发现问题、但值得记录的核查项

| 项 | 证据 |
| --- | --- |
| i18n key 与错误码解耦 | 错误码已改为 `UPPER_SNAKE`，i18n 仍用 `error.*` 连字符；`s.fail(status, code, key)` 里 code 与 key 是两个独立参数，`api/` 中 29 个 key 全部命中两份词典，无缺无多 |
| GC 全关告警 | `probe-gc-disabled-warning.sh`：四种组合下只有 `GC_INTERVAL=0 && !GCEnabled()` 打一条 WARN，其余为 0 |
| `flock` 的可重入问题 | 回收持独占 `flock` 期间，`Commit` 阻塞在共享 `flock` 上但不持有 `Guard` 读锁，不存在「自己等自己」；`app/gc.go:27-36` 先 `gcMu.TryLock` 再取 `Guard`，与 `guarded` 的加锁顺序一致 |
| 句柄与临时文件 | `probe-commit-fds.sh`：40 次提交前后 fd 数都是 7，`tmp/` 无残留，保留 10 个版本；`Commit`、`BlobStore.Write`、`Open`、`readManifest`、`Probe` 的每条错误分支都显式 `Close` 或 `defer` |
| 快照文件名 | `%08d.jsonl` 与 `parseSeq` 对 `>8` 位 seq 退化为「不补零的十进制」，`List` 的排序与 `Open` 的定位都按数值，不会错位 |
| 空 blob 不能绕过校验 | `probe-empty-blob-commit.sh`：把已被回收的空 blob 写进 manifest → `422 MISSING_BLOB`，没有产生悬空引用 |
| HealthCmd 换成 busybox wget | alpine:3 里 wget 是 busybox 多调用二进制；`probe-healthcheck-wget.sh`：200 → 0，404/503/连不上 → 1，与 `curl -f` 的判定一致，`/livez` 恒 200，无行为差异 |
| 内存上界 | `maxLine = 64 KiB` 限制单行；`manifest ≤ 100 000` 条整体进内存是设计取舍（提交上限 64 MiB）；回收同时只持一个 manifest |
| main 的双监听与关闭 | `failures` 容量等于服务数；任一监听失败 `os.Exit(1)`；`Shutdown` 遍历全部 server |

## 6. 待确认（未达到 finding 标准）

1. **持有 `gcMu` 但不等待的回归用例**：F-C2 的复现依赖「持读锁请求 hang」，本轮没有构造（上一轮同类探针可复用）。若确认无法通过外部连接复现，至少应加一个进程内单元测试：读锁被持有时 `TryCollectGarbage` 不应阻塞超过预期时间。
2. **`prune` 的 unlink 没有 fsync 目录**（上一轮待确认 2，仍存在）：[core/snapshots.go:364-379](../../core/snapshots.go#L364-L379)。
3. **非 unix 构建静默退化为空锁**（上一轮待确认 4，仍存在）：[core/lock_other.go](../../core/lock_other.go)。
4. **回收引用集的内存上界**（上一轮待确认 1，仍存在）：`map[string]bool` 保存全部 hash，未做满配实测。
5. **`/v1/snapshots/latest` 与 `/v1/metadata` 在 head 损坏时返回 `INTERNAL`**：DESIGN 第 4 节明确要求 500，但客户端无法区分「服务坏了」与「最新版本坏了」；是否值得一个专用 code（如 `SNAPSHOT_DAMAGED`）由产品决定。
6. **`ADMIN_HOST` 支持 IPv6 时 Quadlet `PublishPort` 的写法**：本机未验证 `[::]`/`::1` 在 Podman 下的发布语法，F-C3 的修复方案需要实机确认。
7. **`go.mod` 的 `go 1.27.4` 是否为模板生成**：若是，应在模板里改成 `go 1.27`（F-C7）；需要知道模板来源才能定性。

## 7. 未验证项

- 断电/崩溃注入：`tmp.Sync` + rename + `syncDir` 只有代码路径证据。
- 上一轮的 `probe-flock-gap.sh` 未重跑（F3 复核依赖代码结构而非运行时复现）。
- ARM64 产物只做了交叉编译与 `file`/`ldd` 检查，未在实机运行。
- 真实 Quadlet 部署（`podman kube play` / Quadlet 单元）未启动，F-C3 的部署结论来自部署描述与路由行为的静态比对。
- 大文件（>64 MiB 提交、256 MiB blob）与高并发登录未重测。

## 8. 附：验证脚本

| 脚本（均在 `scripts/core/`） | 用途 |
| --- | --- |
| `run-all.sh` | 统一入口：必要时 `go build` 到 `/tmp/rev-core-7f92c9/app/sync-center`，生成临时 `config.yaml`，依次跑下面全部探针 |
| `probe-admin-listen.sh` | F-C3/F-C4/F-C5：双监听分区、五种 `ADMIN_*` 组合、前端相对路径 |
| `probe-admin-env-order.sh` | F-C5：`adminEnv` 的校验顺序（含 `adminprobe_test.go.txt` 临时探针） |
| `probe-admin-args.sh` | 单场景启动 + 日志观察（`ok`/`host-only`/`port-only`/`bad-host`/`same`/`wildcard`） |
| `probe-admin-same-socket.sh` | F-C4：文本不同、socket 相同的两种组合 |
| `probe-admin-frontend-paths.sh` | F-C3：面板页面与产物里的 API 路径 |
| `probe-gc-damaged-body.sh` | **F-C1**：正文损坏 → 读取 200 夹坏行、回收 500 |
| `probe-damaged-head-gc.sh` | 对照：首行损坏 → 409 `DAMAGED_SNAPSHOT` |
| `probe-empty-blob-commit.sh` | 空 blob 不能绕过校验 |
| `probe-error-codes.sh` | F-C6：错误体字段与本地化 |
| `probe-gc-disabled-warning.sh` | GC 全关告警 |
| `probe-commit-fds.sh` | 句柄/临时文件/版本保留 |
| `probe-route-table.sh` | 路由与鉴权顺序快照 |
| `probe-healthcheck-wget.sh` | HealthCmd 的 wget 语义（需要 podman） |

探针全部在 `/tmp/rev-core-7f92c9/` 下的独立临时 `DATA_DIR` 与 18110–18191 空闲端口上起自建实例，退出时 kill；未访问、未影响 18080 上的主服务。