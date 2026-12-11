# AGENTS.md

本文件是 sync-center 的项目级约定。与通用规范冲突时，优先级为 `DESIGN.md` > 本文件 > 通用技能规范
（`create-lite-go-web-app`）。

## 1. 与通用技能规范的有意差异

以下取舍已写进 `DESIGN.md`，是本项目的既定设计，不要按通用规范「纠正」：

- `TZ` 不预定：为空时沿用运行环境时区（容器里没有 `/etc/localtime` 即 UTC），非空只校验合法地名，不改 `time.Local`。
- 服务端不保存共享密钥：全部请求由设备 ed25519 私钥签名，`deviceId` 首次写入时绑定公钥。
- 管理面登录走 Argon2id，统一延迟为 1 秒加 0–200 ms 抖动。
- 部署用 Quadlet 单容器 `sync-center.container`；运行镜像是 distroless，容器内没有 shell 与 `wget`，健康检查由外部探针打 `/livez`。
- 项目以 Linux 为运行目标；Windows 只做编译与试跑，目录 fsync 在 Windows 上是空操作。

## 2. 工程约定

- 提交前 `go vet`、`go test`、前端 `pnpm typecheck` / `pnpm lint` / `pnpm format:check`、`cargo build` 必须全绿；改到二进制时交叉编译四端（linux / windows × amd64 / arm64）。
- 行为变更要同步 `DESIGN.md` 与 `README.md`。
- 提交信息一行一个正交改动，只写做了什么，不写细节与原因。
- 推送同时覆盖两个远端：`git push origin main` 与 `git push local main`。
- 仓库里不提交真实凭据：`sync-center.container` 与示例环境变量一律用占位值。
