# sync-center

设备间的文件同步中心。服务端保存按 namespace 组织的只追加车道，以及全局去重的 blob。车道之间完全独立：一次上传只改变发起车道自己的历史；跨车道内容通过 `down --namespace/--deviceId` 指定来源、再 `up --force` 推回的方式引入。

服务端不保存任何共享密钥：每个请求由设备的 ed25519 私钥签名，`deviceId` 在首次写入时绑定到该公钥，此后不可更换。

## 结构

| 目录 | 内容 |
|---|---|
| `server/` | Go 服务端：数据面 `/api/v2/{namespace}/{deviceId}`、管理面 `/api/admin`、内嵌管理面板 |
| `client/` | Rust 客户端 `syncc`：`init` / `up` / `down` / `report` |
| `dist/` | 客户端构建产物 `syncc`（git 忽略，由 `cargo build` 生成） |
| `DESIGN.md` | 设备绑定、签名与 nonce、存储布局、API、错误码 |

## 本地运行

```bash
export ADMIN_PASSWORD="$(openssl rand -hex 16)"
export READYZ_TOKEN="$(openssl rand -hex 16)"
export DATA_DIR="$PWD/server/.data"
export PORT=8080
mkdir -p .dist
(cd server/frontend && pnpm install --frozen-lockfile && pnpm build)
(cd server && CGO_ENABLED=0 go build -ldflags="-w -s" -trimpath -o ../.dist/sync-center-server-linux-amd64 .)
./.dist/sync-center-server-linux-amd64
```

管理面板：<http://127.0.0.1:8080/>（口令为 `ADMIN_PASSWORD`）。设备无需预先注册：客户端第一次 `up` 时，服务端把 `deviceId` 绑定到请求签名所用的公钥；换一把公钥写同一 `deviceId` 会得到 `403 DEVICE_OWNED`。

用容器跑（数据仍在 `server/.data`，容器退出即删除）：

```bash
podman build -f server/Dockerfile -t localhost/sync-center:v2 .
set -a; . server/.env.local; set +a
podman run --rm -d --name sync-center -p 8080:8080 \\
    -v "$PWD/server/.data:/data" \\
    -e ADMIN_PASSWORD -e READYZ_TOKEN -e TZ=Asia/Shanghai -e DATA_DIR=/data \\
    localhost/sync-center:v2
podman logs -f sync-center
```

## 构建与发版

交叉编译四端到 `.dist/`（`CGO_ENABLED=0`，纯静态）：

```bash
(cd server/frontend && pnpm install --frozen-lockfile && pnpm build)
mkdir -p .dist
for os in linux windows; do
  for arch in amd64 arm64; do
    suffix=""; [ "$os" = windows ] && suffix=".exe"
    (cd server && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \\
      go build -ldflags="-w -s -X main.version=dev" -trimpath \\
      -o "../.dist/sync-center-server-$os-$arch$suffix" .)
  done
done
```

| 平台 | 产物 |
|---|---|
| linux/amd64 | `.dist/sync-center-server-linux-amd64` |
| linux/arm64 | `.dist/sync-center-server-linux-arm64` |
| windows/amd64 | `.dist/sync-center-server-windows-amd64.exe` |
| windows/arm64 | `.dist/sync-center-server-windows-arm64.exe` |

版本号由 `VERSION` 注入（`-ldflags "-X main.version=..."`），本地直接构建保持 `dev`，启动日志的 `version` 字段可见。

发版用 `vYYYY.MM.DD-x`（`x` 为当日第 x 次发版），打 tag 即触发 Release：

```bash
git tag -a v2026.12.11-1 -m "release v2026.12.11-1"
git push origin v2026.12.11-1
git push local v2026.12.11-1
```

CI 依次跑测试、构建四端二进制与多架构镜像（版本 tag 与 `latest`，推 GHCR 与 ACR）、创建 GitHub Release 并附二进制。补发用手动运行 Release 工作流填版本号，同名资产覆盖。

提交前前端检查：

```bash
pnpm --dir server/frontend typecheck
pnpm --dir server/frontend lint
pnpm --dir server/frontend format:check
```

## 客户端

```bash
cargo build --release --manifest-path client/Cargo.toml
mkdir -p dist && cp client/target/release/syncc dist/syncc

# 首次运行生成 ~/.config/syncc/config.toml 与 device.key，输出身份后退出
./dist/syncc --remote http://127.0.0.1:8080 up ~/notes

# 之后
./dist/syncc up ~/notes              # 上传目录内容并提交快照
./dist/syncc down ~/notes            # 拉取最新快照，让目录与之一致
./dist/syncc down ~/notes --seq 3    # 回滚到指定快照
./dist/syncc down ~/notes --namespace notes --deviceId other  # 从另一车道拉取
./dist/syncc up ~/notes --force      # 忽略本地 seq，按远端 head 追加
./dist/syncc report ~/notes          # 配置、私钥、清单、锁与连通性
```

所有命令向 stdout 输出单个 JSON 对象，`--pretty` 时缩进；错误写 stderr，同样是 JSON，并带退出码。

```json
{"ok":true,"command":"up","dir":"/home/me/notes","manifest":"/home/me/notes/.sync/sync.toml","namespace":"notes","deviceId":"laptop-a1b2","scanned":12,"uploaded":2,"reused":10,"changed":true,"head":7,"parent":6,"createdAt":1796704392,"skipped":[]}
```

配置在 `~/.config/syncc/config.toml`，私钥在 `~/.config/syncc/device.key`（0600）；`--remote`、`--config`、`--device-key` 为全局选项，`--namespace`、`--deviceId` 属于各子命令。同步清单为 `<dir>/.sync/sync.toml`（TOML），缺省为整目录、`strategy = "update"`；`namespace` 优先级为 `--namespace` > 清单 > 配置。详见 `DESIGN.md` 第 9 节。
