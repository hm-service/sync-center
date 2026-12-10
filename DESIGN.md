# sync-center v2 设计

服务端保存按 namespace 组织的只追加车道，以及全局去重的 blob。车道之间彻底独立：一次上传只改变发起车道自己的历史，服务端不做合并、不做收敛。跨车道内容由客户端 `down --namespace/--deviceId` 指定来源、再 `up --force` 推回的方式引入。

本文件描述当前实现。v1 的旧接口与旧存储不再兼容。

## 1. 范围

服务端提供：

- 设备绑定：`deviceId` 首次写入时绑定请求公钥，无需事先注册；
- 每台设备在任意 namespace 下一条只追加车道，快照不可变；
- 按 sha256 寻址的 blob，全局一份，跨 namespace 去重；
- 请求完整性与身份由 ed25519 签名保证，服务端不保存任何共享密钥；
- 管理面：浏览设备与车道、打标签、触发回收；
- 浏览用前端，随二进制内嵌。

服务端不提供：设备注册表与设备名、跨车道合并、冲突解决、删除传播、路径级权限、端到端加密。

## 2. 模型

| 概念 | 说明 |
|---|---|
| device | `deviceId` 与公钥的绑定，全局唯一，跨 namespace 生效。首次写入时以 TOFU 方式建立；换公钥写同一 `deviceId` 得到 `403 DEVICE_OWNED` |
| namespace | 车道的分组，字符规范与 `deviceId` 相同；首次写入即存在，无需创建 |
| lane | `namespace/deviceId`，一条只追加的历史，`seq` 从 1 开始 |
| snapshot | 车道上的一个点，内容是完整文件清单，不可变；`parent` 指向前一个 `seq`，`0` 表示首条 |
| blob | 按 sha256 寻址的字节，不可变，全局共享 |
| tag | `(namespace, deviceId, seq)` 到 `name` 的一对一映射，每条快照最多一个标签；存 SQLite，名称 1-64 个字母、数字、点、下划线或连字符 |
| head | 车道当前最大的 `seq`，`0` 表示空车道；由快照目录推导，不单独持久化 |

没有 owner 字段，也没有公钥注册表：公钥是身份，`deviceId` 是它占用的名字。

### 准入

| 请求 | 条件 | 失败 |
|---|---|---|
| `GET /api/v2/{ns}/{dev}` | 设备已绑定且公钥一致 | `404 LANE_UNKNOWN` / `403 DEVICE_OWNED` |
| 读快照、读 blob、`HEAD` blob | 签名有效 | `401` |
| 提交快照 | 绑定成功（首次即绑定） | `403 DEVICE_OWNED` |
| 上传 blob | 未绑定时放行；已绑定需一致 | `403 DEVICE_OWNED` |

blob 上传对未绑定设备放行，是为了让首次同步先传内容、再在提交时完成绑定。

## 3. 签名

设备持有一对 ed25519 密钥，私钥只存在于本地。请求头：

| 头 | 出现于 | 内容 |
|---|---|---|
| `X-Syncc-Pubkey` | 全部 | base64 ed25519 公钥 |
| `X-Syncc-Signature` | 全部 | base64 标准编码的 64 字节签名 |
| `X-Syncc-Time` | 读 | Unix 毫秒 |
| `X-Syncc-Nonce` | 写 | 单调递增的整数，客户端用毫秒时间戳 |

被签名消息由字段以 `\0` 连接，字段内不含 `\0`，拼接无歧义；数字一律十进制，无前导零。

```
manifest = "sync-center/v2/manifest" \0 namespace \0 deviceId \0 nonce \0 条目串
blob     = "sync-center/v2/blob" \0 namespace \0 deviceId \0 nonce \0 sha256
read     = "sync-center/v2/read" \0 namespace \0 deviceId \0 time \0 method \0 path

条目串 = 按 path 的 UTF-8 字节序排序后逐条拼接：
         path \0 sha256 \0 size \0 mode \0 mtime \n
```

`namespace` 与 `deviceId` 都参与签名，同一份内容换一条车道提交不会得到相同签名。读请求使用 `X-Syncc-Time`，窗口 ±600 秒，超出返回 `401 TIME_SKEW`；读不需要 nonce，重放同一请求得到相同响应。

写请求的 nonce 在车道内严格递增，否则 `409 NONCE_REPLAY`。服务端只在进程内记录 nonce（`map[string]uint64`），重启后归零；这不放松任何校验：重放旧提交必然因 `parent` 不等于当前 `head` 而得到 `412 REF_MOVED`，内容相同的提交走幂等分支，不产生新快照。

`POST /snapshots` 先解析 JSON 再验签，请求体上限 64 MiB；blob 上传先验签再收流，并用 `Content-Length` 提前拒绝超限请求。

## 4. 存储布局

```
data/
├── meta.db (+ -shm/-wal)          设备绑定与标签
├── namespaces/<ns>/<deviceId>/00000001.jsonl
├── blobs/<sha256[0:2]>/<sha256[2:4]>/<sha256>
└── tmp/
```

目录权限 0700，文件 0600。`meta.db` 在首次建表后 chmod 0600，避免 SQLite 以默认权限创建。

快照文件名 `%08d.jsonl`，补零只为目录整齐，排序按数值解析；读取首行后与文件名中的 `seq` 比对，不一致视为损坏。

```
{"seq":12,"createdAt":1762870000,"parent":11,"nonce":1765000000123,"totalBytes":812345}
{"path":"notes/todo.md","sha256":"<hex64>","size":123,"mode":420,"mtime":1794419423123}
```

条目按 `path` 的 UTF-8 字节序排序；`createdAt` 是 Unix 秒，`mtime` 是 Unix 毫秒，`mode` 只含权限位。

写入流程：`tmp/` 下写临时文件 → `fsync` → `rename` 到正式位置 → `fsync` 目录。blob 同样先写临时文件，校验长度与 sha256 后原子移入分片目录；已存在时直接返回成功，不重复落盘。

`head` 由车道目录内的最大 `seq` 推导，没有独立的引用文件；崩溃可能留下 `seq > head` 的孤儿快照，下次提交写到同一 `seq` 时覆盖它。

## 5. 元数据

`meta.db` 只存两张表，SQL 全部集中在 `db/db.go`：

```sql
CREATE TABLE device (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id TEXT NOT NULL UNIQUE,
  pubkey TEXT NOT NULL
);
CREATE TABLE tag (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  namespace TEXT NOT NULL,
  device_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  tag TEXT NOT NULL,
  UNIQUE (namespace, device_id, tag),
  UNIQUE (namespace, device_id, seq)
);
```

DSN 为 WAL + `synchronous(FULL)` + `busy_timeout(5000)`，连接数固定为 1；进程内互斥锁串行化写入。服务端按单实例部署，不做跨进程协调。

标签写入先删掉该快照原有的标签，再用 `ON CONFLICT(namespace, device_id, tag) DO UPDATE SET seq = excluded.seq` 插入：同名标签从旧快照移走后，旧快照不再有标签。标签名不合法返回 `422 TAG_INVALID`，删除不存在的标签返回 `404 TAG_NOT_FOUND`。

提交判定顺序：

1. 解析 JSON（`400 BAD_REQUEST`），校验 manifest 结构、路径与 sha256（`422 MANIFEST_INVALID`）；
2. 验签（`401`）；
3. 绑定 `deviceId`：未绑定则写入当前公钥，已绑定且不同则 `403 DEVICE_OWNED`；
4. 空车道忽略 `parent`，按 `0` 处理；车道已有内容时 `parent` 必须等于 `head`，否则 `412 REF_MOVED` 并返回 `head`；请求体 `force` 为真时跳过这项检查，一律以 `head` 为父；
5. `nonce` 大于该车道已记录的值，否则 `409 NONCE_REPLAY`；
6. 每个 `sha256` 的 blob 存在且大小一致，否则 `422 BLOB_MISSING` / `422 BLOB_MISMATCH`；
7. 与 `head` 内容相同时不新增快照，仍推进 nonce，返回 `200` 与当前 `seq`；
8. 否则写快照、推进 nonce，并按 `RETAIN_PER_DEVICE` 裁剪。

裁剪失败不影响提交本身：多余的旧快照不影响正确性，回收会处理不再被引用的 blob。

服务端按 `api → app → core / db` 单向依赖分层：`api` 只做 HTTP 与路由，`app` 是用例层，`core` 放协议错误、签名消息与快照元数据等纯逻辑，`db` 是唯一出现 SQL 的包，`httpx` 负责 JSON 与客户端地址，`i18n` 提供按语言的文案；`internal/testenv` 提供测试用的临时实例。

## 6. 数据面 API

全部路径在 `/api/v2/{namespace}/{deviceId}` 下，全部要求签名；错误体为 `{"code":"<code>","detail":"<text>"}`，`detail` 按请求的 `Accept-Language` 渲染，响应带 `Content-Language` 与 `Vary: Accept-Language`。

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/api/v2/{namespace}/{deviceId}` | 车道状态 |
| `POST` | `.../snapshots` | 提交快照 |
| `GET` | `.../snapshots` | 列表，`?limit=` 默认 20，最大 200 |
| `GET` | `.../snapshots/latest` | 最新快照 |
| `GET` | `.../snapshots/{seq}` | 指定快照 |
| `PUT` | `.../blobs/{sha256}` | 上传，body 为原始字节 |
| `HEAD` | `.../blobs/{sha256}` | 存在 204，否则 404 |
| `GET` | `.../blobs/{sha256}` | 下载 |

路径段不合法返回 `422 LANE_INVALID`。blob 全局一份，路径中的车道只用于签名与准入判断。

车道状态：

```json
{"namespace":"notes","deviceId":"laptop-a1b2","head":12,"lane":"notes/laptop-a1b2","tags":{"daily":3}}
```

未绑定设备返回 `404 LANE_UNKNOWN`；已绑定但尚无快照时返回同一结构、`head` 为 `0`。

提交请求体与响应：

```json
{"nonce":1765000000123,"parent":11,"files":[{"path":"notes/todo.md","sha256":"<hex64>","size":123,"mode":420,"mtime":1794419423123}]}
```

```json
{"seq":12,"createdAt":1762870000,"parent":11}
```

新增快照返回 `201`；内容与 `head` 相同返回 `200`，`seq` 为当前 head。`parent` 是本次实际生效的父序号：空车道恒为 `0`，即便请求里带了旧值，因此换 `deviceId` 或 `namespace` 后可以直接 `up`。请求体带 `"force":true` 时，非空车道也忽略请求里的 `parent`，按当前 `head` 追加，响应中的 `parent` 即该 `head`。`mode` 可省略，默认 `420`；`mtime` 可省略，默认 `0`。车道非空且 `parent` 不匹配返回 `412 REF_MOVED`，响应体额外带 `{"head":<当前 head>}`，客户端据此重新对齐。

快照响应：

```json
{"seq":12,"createdAt":1762870000,"parent":11,"totalBytes":812345,"files":[{"path":"notes/todo.md","sha256":"<hex64>","size":123,"mode":420,"mtime":1794419423123}]}
```

列表响应不含 `files`，只给 `seq`、`createdAt`、`parent`、`nonce`、`totalBytes`、`fileCount`。

路径校验：非空、相对、以 `/` 分隔、无 `.`/`..`/空段、无反斜杠、长度 ≤ 1024、非控制字符；重复 `path` 直接 `422 MANIFEST_INVALID`。每个具体路径都有同路径的无方法兜底，方法不匹配返回 `405` 与 `Allow`，不会落到站点兜底。

## 7. 管理面 API

管理面用口令登录换会话 cookie，`Authorization: Bearer <session>` 同样接受，便于脚本。口令只以 Argon2id 摘要存在于内存。`ADMIN_HOST` 与 `ADMIN_PORT` 同时设置时，管理面与面板监听独立地址；否则与数据面共用端口。

| 方法 | 路径 | 说明 |
|---|---|---|
| `POST` | `/api/admin/login` | `{password}` → 204 + cookie |
| `POST` | `/api/admin/logout` | 204 |
| `GET` | `/api/admin/session` | `{authenticated:bool}` |
| `GET` | `/api/admin/overview` | 汇总 |
| `GET` | `/api/admin/devices` | 设备绑定列表 |
| `GET` | `/api/admin/lanes` | 车道列表 |
| `GET` | `/api/admin/lanes/{namespace}/{deviceId}` | 详情与最近 10 条快照 |
| `GET` | `.../snapshots` | 快照列表，`?limit=` 默认 50，最大 500 |
| `GET` | `.../snapshots/{seq}` | 完整快照 |
| `POST` | `.../tags` | `{name,seq}`，204 |
| `DELETE` | `.../tags/{name}` | 204 |
| `GET` | `/api/admin/blobs` | `?offset=&limit=` |
| `POST` | `/api/admin/gc` | 触发回收，`{removed,durationMs}` |

`overview`：

```json
{"devices":5,"lanes":5,"snapshots":8,"blobs":95,"blobBytes":51611836,"activeGc":false}
```

设备条目：

```json
{"deviceId":"laptop-a1b2","pubkey":"<base64>","lanes":2}
```

车道条目：

```json
{"namespace":"notes","deviceId":"laptop-a1b2","ref":"notes/laptop-a1b2","pubkey":"<base64>","head":12,"snapshots":12,"bytes":812345,"tags":{"daily":3},"createdAt":1762870000,"updatedAt":1762870000}
```

`createdAt` 是首条快照的时间，`updatedAt` 是 head 的时间，空车道两者均为 `0`。

blob 列表：`{"blobs":[{"sha256":"...","size":123}],"total":120,"offset":0,"limit":100}`。

## 8. 前端

Vue 3 + TypeScript + Vite，源码在 `frontend/`，构建产物 `frontend/dist` 由根目录 `web.go` 的 `//go:embed all:frontend/dist` 嵌入二进制。组件样式使用 `scoped css`，只有跨组件的基础样式留在全局 `styles.css`。

前端工具链：Node 26.15.0、pnpm 12.28.0。ESLint 只查正确性（`pnpm lint`，配置见 `eslint.config.js`），排版交给 Prettier（`pnpm format` 写入、`pnpm format:check` 检查，`i18n/` 与产物目录不参与）；类型检查为 `pnpm typecheck`。

| 路径 | 内容 |
|---|---|
| `/login` | 口令登录 |
| `/` | 概览：命名空间与设备统计 |
| `/n/{namespace}` | 该命名空间下的设备 |
| `/n/{namespace}/d/{deviceId}` | 快照时间线、行内标签 |
| `/system` | 设备表、存储统计与回收 |
| `/system/blobs` | blob 列表与分页 |

标签在快照行内操作：时间后显示标签 chip（`×` 删除，点击名字可改），无标签时显示 `+ 标签`；输入名称回车即把该标签指向这一行，设置后原地显示。

前端不持有设备私钥，所有写操作走管理面接口。界面文案取自 `frontend/i18n/zh-cn.lang` 与 `en-us.lang`，语言按 `navigator.languages` 选择，请求随带同语言的 `Accept-Language`；服务端只回渲染好的 `detail`，前端不重复维护错误文案。

## 9. 客户端

Rust 实现，二进制 `syncc`，`up` 与 `down` 显式区分方向，不做自动同步。所有命令只输出 JSON。

```
syncc [OPTIONS] <COMMAND>

OPTIONS:
  --remote <URL>          覆盖配置中的 remote.url
  --config <PATH>         缺省 ~/.config/syncc/config.toml
  --device-key <PATH>     缺省与配置同目录的 device.key
  --sync-config <PATH>    独立同步清单（paths 必须是绝对路径）
  --pretty                缩进输出 JSON

  init [--namespace NAME] [--deviceId ID]                  生成配置与私钥，输出身份
  up <dir> [--force] [--namespace NAME] [--deviceId ID]    上传目录内容并提交快照
  down <dir> [--seq N] [--namespace NAME] [--deviceId ID]  下载快照并让目录内容与之一致
  report [dir] [--namespace NAME] [--deviceId ID]          输出配置、私钥、清单、锁与连通性检查
```

输出契约：

| 命令 | 字段 |
|---|---|
| `init`，或首次 `up`/`down` | `created`、`identity{config,key,namespace,deviceId,pubkey,fingerprint}` |
| `up` | `dir`、`manifest`、`namespace`、`deviceId`、`scanned`、`uploaded`、`reused`、`changed`、`head`、`parent`、`createdAt`、`skipped[]` |
| `down` | `dir`、`manifest`、`strategy`、`snapshot{seq,parent,createdAt,totalBytes}`、`reused`、`downloaded`、`written`、`skipped[]` |
| `report` | `warnings`、`checks[{id,status,detail}]`、`config`、`key`、`manifest`、`lane` |

`skipped` 是扫描阶段跳过的条目，每项 `{path,reason}`。错误写 stderr，结构为 `{"ok":false,"command":...,"error":{"kind","message","exitCode"}}`，冲突时额外带 `head`。退出码：`0` 成功，`2` 用法/配置，`3` 网络，`4` 认证，`5` 冲突（`409`/`412`），`6` 本地 IO。

配置 `~/.config/syncc/config.toml`（TOML）：

```toml
[remote]
url = "https://sync.example.com"

[identify]
namespace = "notes"
device_id = "laptop-a1b2"
```

私钥单独存放为 `device.key`（0600）：32 字节种子的 base64。公钥不写入配置，需要时由私钥推导。

首次 `up`/`down` 时若配置与私钥都不存在，会生成二者（namespace 缺省 `default`，deviceId 自动生成），以 JSON 输出身份后正常退出；只存在其中一个时直接报错。`down` 首次运行不下载，源车道参数也不参与身份生成。

车道由 `namespace` 与 `device_id` 确定；首次成功提交时服务端把它绑定到该公钥。`namespace` 依次取 `--namespace`、同步清单中的 `namespace`、配置中的 `[identify] namespace`。

`down` 的 `--namespace` 与 `--deviceId` 指定读取源车道，缺省为自身；签名仍使用本设备的私钥。`up --force` 跳过 `parent` 校验，由服务端按目标车道当前 `head` 追加，因此可以把别处的快照拉下来再推回自己的车道。

同步清单有两种位置：

| 位置 | `paths` 语义 |
|---|---|
| `<dir>/.sync/sync.toml` | 相对 `<dir>` |
| `--sync-config <file>` | 绝对路径，且必须位于 `<dir>` 内 |

两者都没有时同步整个目录。

```toml
namespace = "notes"
paths = ["notes"]
exclude = ["**/*.tmp"]
strategy = "full"
```

| 字段 | 说明 |
|---|---|
| `namespace` | 覆盖配置中的 `[identify] namespace`；`--namespace` 优先级更高 |
| `paths` | 同步范围；缺省为整个目录 |
| `exclude` | 相对 `<dir>` 的 glob；`.sync/` 无条件排除 |
| `strategy` | `update`（缺省）只用 staging 覆盖，`full` 先清空范围内旧内容再部署 |

目录布局：

```
<dir>/
  .sync/
    sync.toml
    state.json
    sync.lock
    staging/
```

`sync.lock` 用 `flock` 独占，同目录的并发实例直接失败。`staging/` 是本次操作的临时副本，成功或失败都会清理。

`up`：

1. 取独占锁，解析清单并扫描，sha256 在复制进 `staging/` 时计算；
2. 对缺失的 blob 先 `HEAD` 再 `PUT`，已记录在 state 中的 sha256 直接跳过；
3. `nonce = max(now_ms, state.nonce + 1)`，以 `parent = state.seq` 提交；`--force` 时服务端忽略该值；
4. `201`/`200` 后写 `state.json`；`412` 输出冲突 JSON 并提示先 `down` 或加 `--force`，不自动重试。

```mermaid
sequenceDiagram
    autonumber
    participant C as syncc
    participant L as 本地目录
    participant S as 服务端

    C->>L: 取锁、解析清单、扫描
    C->>L: 复制进 staging/ 并计算 sha256
    loop 每个不在 state 中的 sha256
        C->>S: HEAD .../blobs/{sha256}
        S-->>C: 204 已存在 / 404 缺失
        opt 404
            C->>S: PUT .../blobs/{sha256}
            S-->>C: 204
        end
    end
    Note over C,S: 请求体 {nonce, parent=state.seq, force, files}
    C->>S: POST .../snapshots
    alt 412 REF_MOVED
        S-->>C: {head}
        Note over C: stderr 输出冲突，退出码 5，不写 state
    else 200 内容未变
        S-->>C: {seq=head, parent=head}
        C->>L: 写 state.json
    else 201 追加
        S-->>C: {seq=head+1, parent=head}
        C->>L: 写 state.json
    end
    Note over C: stdout 输出结果 JSON
```

`down`：

1. 取独占锁，扫描 `/proc/*/fd`，目录内（`.sync/` 除外）有文件被其它进程打开时拒绝执行；
2. 从源车道（`--namespace`/`--deviceId`，缺省自身）取最新（或 `--seq`）快照，只保留清单范围内的条目；
3. 与目标 sha256 相同的本地文件硬链接进 `staging/`，其余按需下载 blob 并校验；
4. 按策略部署：`update`（缺省）直接覆盖，`full` 先清空清单范围内的旧内容；两者都不动范围外的路径；
5. 更新 `state.json` 的 `seq` 与文件表；空车道把两者复位为零。

```mermaid
sequenceDiagram
    autonumber
    participant C as syncc
    participant L as 本地目录
    participant S as 服务端

    C->>L: 取 sync.lock，检查目录内文件未被其它进程占用
    C->>S: GET .../snapshots/latest（或 /{seq}）
    alt 空车道 404 SNAPSHOT_NOT_FOUND
        S-->>C: 404
        C->>L: state.seq = 0，清空文件表
        Note over C: stdout 输出 snapshot: null
    else 有快照
        S-->>C: {seq, parent, createdAt, files}
        C->>L: 按清单过滤目标，扫描当前目录
        C->>L: 相同 sha256 硬链接进 staging/
        loop 其余目标文件
            C->>S: GET .../blobs/{sha256}
            S-->>C: 200 原始字节
            C->>L: 写入 staging/，设置 mode 与 mtime
        end
        Note over C,L: update 直接部署，full 先清空范围内旧内容
        C->>L: staging/ 移入目录，写 state.json {seq, files}
        Note over C: stdout 输出结果 JSON
    end
```

本地状态 `<dir>/.sync/state.json`：

```json
{"seq":12,"nonce":1765000000123,"files":{"notes/todo.md":{"sha256":"...","size":123,"mtime":1794419423123,"mode":420}}}
```

状态只记录「这个目录上次同步到哪里」，不记录身份：车道由配置与清单决定，换 `deviceId` 或 `namespace` 就是换一条车道。目标车道为空时 `up` 直接忽略旧 `seq` 推送，响应里 `parent` 为 `0`；目标车道已有内容时旧 `seq` 与 `head` 不符会得到 `412`，需要先 `down` 或改用 `up --force`。空车道 `down` 仍会把 `seq` 与文件表复位。

## 10. 配置

环境变量：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `TZ` | 空（沿用运行环境） | 非空时必须是合法时区名；只校验，不改 `time.Local` |
| `HOST` | `0.0.0.0` | 数据面监听地址 |
| `PORT` | `8080` | 数据面监听端口 |
| `DATA_DIR` | `/data` | 数据目录 |
| `ADMIN_HOST` | 空 | 管理面地址，与 `ADMIN_PORT` 成对出现 |
| `ADMIN_PORT` | `0` | 管理面端口，不能与 `PORT` 相同 |
| `ADMIN_PASSWORD` | 无默认值 | 管理面口令，16-64 位，只允许字母、数字与下划线 |
| `SESSION_SIGNING_KEY` | 空 | 会话签名密钥，留空则每次启动随机 |
| `READYZ_TOKEN` | 无默认值 | `/readyz` 的 `?token=` |
| `MAX_API_CONCURRENCY` | `128` | 数据面并发上限 |
| `MAX_AUTH_CONCURRENCY` | `32` | 登录并发上限 |
| `MAX_STATIC_CONCURRENCY` | `64` | 页面并发上限 |
| `MAX_BLOB_BYTES` | `268435456` | 单文件上限 |
| `RETAIN_PER_DEVICE` | `0` | 每条车道保留的快照数，0 表示全部保留 |
| `GC_INTERVAL` | `86400` | 自动回收间隔（秒），0 表示不自动 |
| `TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` | 采信转发头的直连 CIDR |

`/livez` 不设并发闸；`/readyz` 使用独立闸（4），并写入再删除 `__probe` 表验证数据目录可写，失败细节只进日志。访问日志为 JSON 写到 stdout，每行含 `client_ip`；只有对端落在 `TRUSTED_PROXIES` 内才采信 `X-Forwarded-For`，从右往左取第一个不可信地址。登录的 Argon2id 并发上限为 4，单次验证补足到 1 秒加 0–200 毫秒。

## 11. 回收与保留

`RETAIN_PER_DEVICE` 大于 0 时，提交后裁掉该车道最旧的多余快照；标签指向的快照不裁。默认不裁剪。

垃圾回收清理两类对象：不被任何存活快照引用的 blob，以及 `tmp/` 中超过 1 小时的临时文件。候选来自 `blobs/` 目录，与各车道存活快照的引用集合求差。回收正在进行时再次触发返回 `423 GC_RUNNING`。

任何快照文件无法解析时回收整体失败并返回 `409 DAMAGED_SNAPSHOT`，不删除任何 blob。

## 12. 错误码

`detail` 是给人看的文案，由 `server/i18n/*.lang` 按 key 提供，`code` 才是稳定标识。文案 key 以 `app.error.` 开头，参数按 `{0}`、`{1}` 填入；未知 key 原样返回，漏翻会直接显示在响应里。

| 码 | HTTP | 含义 |
|---|---|---|
| `BAD_REQUEST` | 400 / 422 | 请求体不是合法 JSON，或查询参数越界 |
| `SIGNATURE_MISSING` | 401 | 缺少签名相关请求头 |
| `SIGNATURE_INVALID` | 401 | 签名验证失败 |
| `PUBKEY_INVALID` | 401 | 公钥不是合法的 ed25519 公钥 |
| `TIME_SKEW` | 401 | 读请求时间超出窗口 |
| `READYZ_TOKEN_INVALID` | 401 | `/readyz` 的 token 不对 |
| `UNAUTHORIZED` | 401 | 管理面未登录或口令不对 |
| `DEVICE_OWNED` | 403 | 设备已绑定另一把公钥 |
| `NOT_FOUND` | 404 | 路径不存在 |
| `LANE_UNKNOWN` | 404 | 设备未绑定或车道不存在 |
| `SNAPSHOT_NOT_FOUND` | 404 | 快照不存在 |
| `BLOB_NOT_FOUND` | 404 | blob 不存在 |
| `TAG_NOT_FOUND` | 404 | 标签不存在 |
| `METHOD_NOT_ALLOWED` | 405 | 方法不允许 |
| `NONCE_REPLAY` | 409 | nonce 未推进 |
| `DAMAGED_SNAPSHOT` | 409 | 快照文件损坏 |
| `REF_MOVED` | 412 | `parent` 与 head 不符，响应带 `head`；`force` 可跳过 |
| `TOO_LARGE` | 413 | 超出大小上限 |
| `LANE_INVALID` | 422 | namespace 或 deviceId 不合规范 |
| `MANIFEST_INVALID` | 422 | manifest 结构不合法 |
| `TAG_INVALID` | 422 | 标签名不合法 |
| `BLOB_MISSING` | 422 | 引用的 blob 不存在 |
| `BLOB_MISMATCH` | 422 | blob 长度、哈希或摘要格式不符 |
| `GC_RUNNING` | 423 | 回收正在进行 |
| `INTERNAL` | 500 | 服务端内部错误 |
| `BUSY` | 503 | 并发闸门排队超时 |
| `UNAVAILABLE` | 503 | `/readyz` 探测失败 |

## 13. 非目标

- 不做跨车道合并、三方 diff 或自动收敛；`up` 与 `down` 的方向由人决定。
- 不做设备注册表与设备名；`deviceId` 只是公钥占用的名字。
- 不做多副本与水平扩展；数据目录必须在本地文件系统。
- 不做端到端加密；传输安全依赖 TLS 或 WireGuard。
- 不做 blob 压缩、断点续传、Range 请求。
- 不做路径级 ACL：任何有效公钥都能读任意已存在车道的快照与 blob，写入则受设备绑定约束。

## 14. 未决

- blob 读取是否额外要求「该设备引用过这个哈希」。当前实现为任意有效公钥可读，哈希本身即能力。
- `sync.toml` 的 glob 语义（是否支持 `!` 取反、大括号展开）。
- 同一目录被多台设备交替使用时，`state.json` 只有一份进度，两台设备会互相推进 `seq`；是否按 `deviceId` 分别保存。

## 15. 构建与发版

| 项 | 说明 |
|---|---|
| 工具链 | Go 1.27.4、Node 26.15.0、pnpm 12.28.0、Rust（客户端） |
| 前端 | `frontend/dist` 由 `go:embed` 嵌入二进制，构建前端后再交叉编译 |
| 四端 | `CGO_ENABLED=0` 纯静态：`.dist/sync-center-server-<os>-<arch>[.exe]`，`os` 取 linux / windows，`arch` 取 amd64 / arm64 |
| 版本号 | `vYYYY.MM.DD-x` 由 `-X main.version` 注入，启动日志的 `version` 字段可见；本地构建为 `dev` |
| Windows 差异 | 系统不支持目录 fsync，`syncDir` 在 Windows 上为空操作（`app/syncdir_windows.go`） |
| CI | push 到 main 只跑测试；tag 或手动运行 Release 构建四端二进制与多架构镜像，并创建 GitHub Release |
