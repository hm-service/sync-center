# syncc

sync-center v2 的命令行客户端（Rust + reqwest blocking）。所有命令只输出 JSON。

## 构建

```bash
cargo build --release   # 产物在 target/release/syncc
```

## 命令

| 命令 | 说明 |
|---|---|
| `syncc init` | 生成配置与私钥，输出 namespace、deviceId、公钥与指纹 |
| `syncc up <dir> [--force]` | 扫描目录、上传缺失的 blob、提交快照 |
| `syncc down <dir> [--seq N] [--namespace NAME] [--deviceId ID]` | 从指定车道下载快照（缺省最新）并让目录内容与之一致 |
| `syncc report [dir]` | 输出配置、私钥、清单、锁与连通性检查 |

全局选项：`--remote`、`--config`、`--device-key`、`--sync-config`、`--pretty`。`--namespace` 与 `--deviceId` 属于各子命令：`init` 生成身份时使用，`up` 与 `report` 覆盖身份，`down` 指定源车道。

## 输出

成功时 stdout 是一个 JSON 对象，`ok` 为 `true`，`command` 是命令名。

| 命令 | 字段 |
|---|---|
| `init`，或首次 `up`/`down` | `created`、`identity{config,key,namespace,deviceId,pubkey,fingerprint}` |
| `up` | `dir`、`manifest`、`namespace`、`deviceId`、`scanned`、`uploaded`、`reused`、`changed`、`head`、`parent`、`createdAt`、`skipped[]` |
| `down` | `dir`、`manifest`、`strategy`、`snapshot{seq,parent,createdAt,totalBytes}`、`reused`、`downloaded`、`written`、`skipped[]` |
| `report` | `warnings`、`checks[{id,status,detail}]`、`config`、`key`、`manifest`、`lane` |

`down` 在车道为空时 `snapshot` 为 `null`，其余计数为 `0`。`up` 的 `parent` 是实际生效的父序号：目标车道为空时服务端忽略本地旧 `seq`，`parent` 为 `0`，因此换 `deviceId` 或 `namespace` 后可以直接推。`changed` 等于 `head != parent`。`up --force` 时服务端忽略本地 `seq`，按目标车道当前 `head` 追加。`skipped` 是扫描阶段跳过的条目（符号链接、非 UTF-8 文件名、不可同步路径），每项 `{path,reason}`；`report` 的 `status` 取 `ok`、`warn`、`missing`。

失败时 stderr 是一个 JSON 对象，退出码非 `0`：

```json
{"ok":false,"command":"up","error":{"kind":"conflict","message":"...","exitCode":5,"head":7}}
```

`kind` 取 `usage`、`network`、`auth`、`conflict`、`io`；`head` 只在冲突时出现。退出码：`2` 用法/配置，`3` 网络，`4` 认证，`5` 冲突（`409`/`412`），`6` 本地 IO（含目录被占用）。

## 跨车道拉取

1. `down --namespace N --deviceId D` 从指定车道读取快照，`state.json` 记录该快照的 `seq`。
2. 随后 `up` 到自身车道时，该 `seq` 与目标车道 `head` 不符，返回 `412`。
3. `up --force` 跳过这项检查，服务端以目标车道当前 `head` 为父追加，响应中的 `parent` 即该 `head`。

## 配置与清单

配置与私钥缺省在 `~/.config/syncc/`：`config.toml` 与 `device.key`（0600，32 字节种子的 base64）。

```toml
[remote]
url = "https://sync.example.com"

[identify]
namespace = "notes"
device_id = "laptop-a1b2"
```

同步清单 `<dir>/.sync/sync.toml` 可选，缺省为整个目录：

```toml
namespace = "notes"
paths = ["notes"]
exclude = ["**/*.tmp"]
strategy = "full"
```

| 字段 | 说明 |
|---|---|
| `namespace` | 覆盖配置中的 `[identify] namespace`，优先级低于 `--namespace` |
| `paths` | 相对 `<dir>` 的同步范围，缺省为整个目录 |
| `exclude` | 相对 `<dir>` 的 glob；`.sync/` 无条件排除 |
| `strategy` | `update`（缺省）只覆盖，`full` 先清空范围内旧内容再部署 |

`--sync-config <file>` 可指定独立清单，此时 `paths` 必须是绝对路径且位于 `<dir>` 内。

目录内状态：`.sync/state.json` 只记录 `seq`、`nonce` 与上次同步的文件表，不记录身份；车道由配置与清单决定。空车道 `down` 会把 `seq` 与文件表复位，换设备或换 namespace 后可直接继续。`.sync/sync.lock` 保证同一目录只有一个实例在写。
