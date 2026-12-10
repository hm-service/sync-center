use std::collections::{BTreeMap, HashSet};
use std::fs;
use std::fs::TryLockError;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use base64::engine::general_purpose::STANDARD;
use base64::Engine;
use ed25519_dalek::SigningKey;
use rand::RngCore;
use serde::Serialize;
use sha2::{Digest, Sha256};

use crate::api::{Api, NonceSource, RemoteFile, Snapshot};
use crate::cli::Cli;
use crate::config::{self, Manifest};
use crate::error::{Error, Result};
use crate::output;
use crate::scan;
use crate::state::{self, FileMeta};

struct Session {
    namespace: String,
    device_id: String,
    api: Api,
}

// ---------------------------------------------------------------- 配置与身份

fn config_path(cli: &Cli) -> Result<PathBuf> {
    match &cli.config {
        Some(path) => Ok(path.clone()),
        None => config::default_config_path(),
    }
}

fn key_path(cli: &Cli, config_file: &Path) -> PathBuf {
    if let Some(path) = &cli.device_key {
        return path.clone();
    }
    config_file
        .parent()
        .map(|dir| dir.join(config::KEY_FILE))
        .unwrap_or_else(|| PathBuf::from(config::KEY_FILE))
}

fn normalize_remote(raw: &str) -> Result<String> {
    let trimmed = raw.trim().trim_end_matches('/');
    if trimmed.is_empty() {
        return Err(Error::usage(
            "没有服务端地址：在配置的 [remote] url 中填写，或用 --remote 指定",
        ));
    }
    let url = reqwest::Url::parse(trimmed)
        .map_err(|err| Error::usage(format!("服务端地址不合法: {err}")))?;
    if url.path() != "/" || url.query().is_some() || url.fragment().is_some() {
        return Err(Error::usage("服务端地址不能带路径、查询参数或片段"));
    }
    Ok(trimmed.to_string())
}

#[derive(Serialize)]
struct Identity {
    config: String,
    key: String,
    namespace: String,
    #[serde(rename = "deviceId")]
    device_id: String,
    pubkey: String,
    fingerprint: String,
}

#[derive(Serialize)]
struct CreatedResult {
    ok: bool,
    command: &'static str,
    created: bool,
    identity: Identity,
}

enum Opened {
    Ready(Session),
    Created(Identity),
}

fn create_identity(
    cli: &Cli,
    config_file: &Path,
    key_file: &Path,
    namespace: Option<&str>,
    device_id: Option<&str>,
) -> Result<Identity> {
    let namespace = namespace.unwrap_or("default").to_string();
    config::validate_name("namespace", &namespace)?;
    let device_id = device_id
        .map(str::to_string)
        .unwrap_or_else(config::generate_device_id);
    config::validate_name("deviceId", &device_id)?;
    let mut seed = [0u8; 32];
    rand::rngs::OsRng.fill_bytes(&mut seed);
    let key = SigningKey::from_bytes(&seed);

    let mut stored = config::StoredConfig::default();
    stored.remote.url = cli
        .remote
        .as_deref()
        .map(|raw| raw.trim().trim_end_matches('/').to_string())
        .unwrap_or_default();
    stored.identify.namespace = namespace.clone();
    stored.identify.device_id = device_id.clone();

    config::save_key(key_file, &key)?;
    config::save_config(config_file, &stored)?;

    Ok(Identity {
        config: path_text(&config_file),
        key: path_text(&key_file),
        namespace,
        device_id,
        pubkey: config::encode_pubkey(&key),
        fingerprint: config::fingerprint(&key),
    })
}

/// 打开会话；namespace 优先级：--namespace > 清单 > 配置。
fn open(cli: &Cli, override_namespace: Option<&str>, source: bool) -> Result<Opened> {
    let config_file = config_path(cli)?;
    let key_file = key_path(cli, &config_file);
    let has_config = config_file.exists();
    let has_key = key_file.exists();

    if !has_config && !has_key {
        // down 的参数指的是源车道，不参与自身身份；首次只生成缺省身份。
        let (namespace, device_id) = if source {
            (override_namespace, None)
        } else {
            (
                cli.command.namespace().or(override_namespace),
                cli.command.device_id(),
            )
        };
        return Ok(Opened::Created(create_identity(
            cli,
            &config_file,
            &key_file,
            namespace,
            device_id,
        )?));
    }
    if !has_config {
        return Err(Error::usage(format!(
            "私钥存在但配置 {} 缺失；恢复配置，或删掉 {} 重新生成",
            config_file.display(),
            key_file.display()
        )));
    }
    if !has_key {
        return Err(Error::usage(format!(
            "配置存在但私钥 {} 缺失；恢复私钥后才能继续",
            key_file.display()
        )));
    }

    let stored = config::load_config(&config_file)?;
    let key = config::load_key(&key_file)?;

    let namespace = if let Some(value) = cli.command.namespace() {
        value.to_string()
    } else if let Some(value) = override_namespace {
        value.to_string()
    } else {
        stored.identify.namespace.clone()
    };
    if namespace.is_empty() {
        return Err(Error::usage(format!(
            "配置 {} 缺少 identify.namespace",
            config_file.display()
        )));
    }
    config::validate_name("namespace", &namespace)?;

    let device_id = match cli.command.device_id() {
        Some(id) => id.to_string(),
        None => stored.identify.device_id.clone(),
    };
    if device_id.is_empty() {
        return Err(Error::usage(format!(
            "配置 {} 缺少 identify.device_id",
            config_file.display()
        )));
    }
    config::validate_name("deviceId", &device_id)?;

    let remote = match &cli.remote {
        Some(raw) => normalize_remote(raw)?,
        None => normalize_remote(&stored.remote.url)?,
    };

    let api = Api::new(&remote, &namespace, &device_id, key)?;
    Ok(Opened::Ready(Session {
        namespace,
        device_id,
        api,
    }))
}

// ---------------------------------------------------------------- 命令

pub fn init(cli: &Cli) -> Result<()> {
    let config_file = config_path(cli)?;
    let key_file = key_path(cli, &config_file);
    let has_config = config_file.exists();
    let has_key = key_file.exists();
    if has_config && has_key {
        let stored = config::load_config(&config_file)?;
        let key = config::load_key(&key_file)?;
        let identity = Identity {
            config: path_text(&config_file),
            key: path_text(&key_file),
            namespace: stored.identify.namespace,
            device_id: stored.identify.device_id,
            pubkey: config::encode_pubkey(&key),
            fingerprint: config::fingerprint(&key),
        };
        return output::print(
            cli,
            &CreatedResult {
                ok: true,
                command: "init",
                created: false,
                identity,
            },
        );
    }
    if has_config != has_key {
        return Err(Error::usage(format!(
            "配置与私钥只存在其一（{}、{}），请先修复",
            config_file.display(),
            key_file.display()
        )));
    }
    let identity = create_identity(
        cli,
        &config_file,
        &key_file,
        cli.command.namespace(),
        cli.command.device_id(),
    )?;
    output::print(
        cli,
        &CreatedResult {
            ok: true,
            command: "init",
            created: true,
            identity,
        },
    )
}

#[derive(Serialize)]
struct UpResult {
    ok: bool,
    command: &'static str,
    dir: String,
    manifest: String,
    namespace: String,
    #[serde(rename = "deviceId")]
    device_id: String,
    scanned: usize,
    uploaded: usize,
    reused: usize,
    changed: bool,
    head: u64,
    parent: u64,
    #[serde(rename = "createdAt")]
    created_at: i64,
    skipped: Vec<scan::Skipped>,
}

pub fn up(cli: &Cli, dir: &Path, force: bool) -> Result<()> {
    let dir = canonical_dir(dir)?;
    let _lock = DirLock::acquire(&dir, false)?;
    let manifest = config::resolve_manifest(&dir, cli.sync_config.as_deref())?;
    let session = match open(cli, manifest.namespace.as_deref(), false)? {
        Opened::Created(identity) => {
            return output::print(
                cli,
                &CreatedResult {
                    ok: true,
                    command: "up",
                    created: true,
                    identity,
                },
            );
        }
        Opened::Ready(session) => session,
    };
    let scan = scan::scan(&dir, &manifest, false)?;

    let staging = Staging::new(&dir)?;
    let mut staged: BTreeMap<String, FileMeta> = BTreeMap::new();
    for file in &scan.files {
        let destination = staging.path().join(&file.path);
        let (sha256, size) = stage_file(&file.abs, &destination, file.meta.mode, file.meta.mtime)?;
        staged.insert(
            file.path.clone(),
            FileMeta {
                sha256,
                size,
                mtime: file.meta.mtime,
                mode: file.meta.mode,
            },
        );
    }

    let mut state = state::load(&dir)?;
    let known: HashSet<String> = state.files.values().map(|meta| meta.sha256.clone()).collect();
    let mut nonces = NonceSource::new(state.nonce);
    let mut uploaded = 0usize;
    let mut reused = 0usize;
    let mut seen: HashSet<String> = HashSet::new();
    for (path, meta) in &staged {
        if !seen.insert(meta.sha256.clone()) {
            continue;
        }
        if known.contains(&meta.sha256) || session.api.blob_exists(&meta.sha256)? {
            reused += 1;
            continue;
        }
        let handle = fs::File::open(staging.path().join(path))
            .map_err(|err| Error::io_context(&staging.path().join(path), "打开暂存文件失败", err))?;
        session.api.put_blob(&meta.sha256, nonces.next(), handle)?;
        uploaded += 1;
    }

    let nonce = nonces.next();
    let parent = state.seq;
    let result = session.api.commit(nonce, parent, &staged, force)?;

    state.seq = result.seq;
    state.nonce = nonce;
    state.files = staged;
    state.save(&dir)?;

    output::print(
        cli,
        &UpResult {
            ok: true,
            command: "up",
            dir: path_text(&dir),
            manifest: plain(&manifest.source),
            namespace: session.namespace,
            device_id: session.device_id,
            scanned: scan.files.len(),
            uploaded,
            reused,
            changed: result.seq != result.parent,
            head: result.seq,
            parent: result.parent,
            created_at: result.created_at,
            skipped: scan.skipped,
        },
    )
}

#[derive(Serialize)]
struct SnapshotInfo {
    seq: u64,
    parent: u64,
    #[serde(rename = "createdAt")]
    created_at: i64,
    #[serde(rename = "totalBytes")]
    total_bytes: i64,
}

#[derive(Serialize)]
struct DownResult {
    ok: bool,
    command: &'static str,
    dir: String,
    manifest: String,
    strategy: &'static str,
    snapshot: Option<SnapshotInfo>,
    reused: usize,
    downloaded: usize,
    written: usize,
    skipped: Vec<scan::Skipped>,
}

pub fn down(cli: &Cli, dir: &Path, seq: Option<u64>) -> Result<()> {
    let dir = canonical_dir(dir)?;
    let _lock = DirLock::acquire(&dir, false)?;
    check_busy(&dir)?;

    let manifest = config::resolve_manifest(&dir, cli.sync_config.as_deref())?;
    let session = match open(cli, manifest.namespace.as_deref(), true)? {
        Opened::Created(identity) => {
            return output::print(
                cli,
                &CreatedResult {
                    ok: true,
                    command: "down",
                    created: true,
                    identity,
                },
            );
        }
        Opened::Ready(session) => session,
    };

    let mut reused = 0usize;
    let mut downloaded = 0usize;
    let mut written = 0usize;
    let mut skipped = Vec::new();
    let mut snapshot_info: Option<SnapshotInfo> = None;

    if let Some(snapshot) = session.api.snapshot(seq)? {
        let target = scoped_target(&snapshot, &manifest)?;
        let current = scan::scan(&dir, &manifest, true)?;
        skipped = current.skipped;

        let staging = Staging::new(&dir)?;
        for file in &current.files {
            if let Some(meta) = target.get(&file.path) {
                if meta.sha256 == file.meta.sha256 {
                    link_or_copy(&file.abs, &staging.path().join(&file.path))?;
                    reused += 1;
                }
            }
        }

        for (path, meta) in &target {
            let destination = staging.path().join(path);
            if destination.exists() {
                continue;
            }
            download_blob(&session.api, &meta.sha256, &destination, meta)?;
            downloaded += 1;
        }

        match manifest.strategy {
            config::Strategy::Full => clear_scope(&dir, &manifest)?,
            config::Strategy::Update => {}
        }
        move_tree(staging.path(), &dir)?;
        drop(staging);

        let mut state = state::load(&dir)?;
        state.seq = snapshot.seq;
        state.files = target;
        state.save(&dir)?;

        written = state.files.len();
        snapshot_info = Some(SnapshotInfo {
            seq: snapshot.seq,
            parent: snapshot.parent,
            created_at: snapshot.created_at,
            total_bytes: snapshot.total_bytes,
        });
    } else {
        // 空车道没有内容可部署，但要把书签复位：换设备或换 namespace 后，
        // 旧的 seq 会让下一次 up 立刻 412，而这里正是恢复点。
        let mut state = state::load(&dir)?;
        state.seq = 0;
        state.files.clear();
        state.save(&dir)?;
    }

    output::print(
        cli,
        &DownResult {
            ok: true,
            command: "down",
            dir: path_text(&dir),
            manifest: plain(&manifest.source),
            strategy: manifest.strategy.as_str(),
            snapshot: snapshot_info,
            reused,
            downloaded,
            written,
            skipped,
        },
    )
}

#[derive(Serialize)]
struct Check {
    id: &'static str,
    status: &'static str,
    detail: String,
}

fn path_text(path: &Path) -> String {
    plain(&path.display().to_string())
}

/// 去掉 Windows canonicalize 引入的 \\?\ 前缀。
fn plain(text: &str) -> String {
    match text.strip_prefix(r"\\?\") {
        Some(rest) => rest.to_string(),
        None => text.to_string(),
    }
}

fn check(id: &'static str, status: &'static str, detail: String) -> Check {
    Check {
        id,
        status,
        detail,
    }
}

/// 私钥权限检查；非 unix 平台没有权限位，返回空。
#[cfg(unix)]
fn key_mode(key_file: &Path, checks: &mut Vec<Check>) -> (Option<String>, Option<bool>) {
    use std::os::unix::fs::PermissionsExt;
    match fs::metadata(key_file) {
        Ok(metadata) => {
            let mode = metadata.permissions().mode() & 0o777;
            let mode_ok = mode == 0o600;
            checks.push(check(
                "key.mode",
                if mode_ok { "ok" } else { "warn" },
                if mode_ok {
                    format!("0o{mode:o}")
                } else {
                    format!("0o{mode:o}，应为 0o600")
                },
            ));
            (Some(format!("0o{mode:o}")), Some(mode_ok))
        }
        Err(err) => {
            checks.push(check("key.mode", "warn", format!("读取权限失败: {err}")));
            (None, None)
        }
    }
}

#[cfg(not(unix))]
fn key_mode(_key_file: &Path, _checks: &mut Vec<Check>) -> (Option<String>, Option<bool>) {
    (None, None)
}

#[derive(Serialize)]
struct ConfigInfo {
    path: String,
    namespace: String,
    #[serde(rename = "deviceId")]
    device_id: String,
    #[serde(rename = "remoteUrl")]
    remote_url: String,
}

#[derive(Serialize)]
struct KeyInfo {
    path: String,
    pubkey: String,
    fingerprint: String,
    mode: Option<String>,
    #[serde(rename = "modeOk")]
    mode_ok: Option<bool>,
}

#[derive(Serialize)]
struct ManifestInfo {
    path: String,
    namespace: Option<String>,
    files: usize,
}

#[derive(Serialize)]
struct LaneInfo {
    head: u64,
    lane: String,
}

#[derive(Serialize)]
struct ReportResult {
    ok: bool,
    command: &'static str,
    warnings: usize,
    checks: Vec<Check>,
    config: Option<ConfigInfo>,
    key: Option<KeyInfo>,
    manifest: Option<ManifestInfo>,
    lane: Option<LaneInfo>,
}

pub fn report(cli: &Cli, dir: Option<&Path>) -> Result<()> {
    let config_file = config_path(cli)?;
    let key_file = key_path(cli, &config_file);
    let mut checks: Vec<Check> = Vec::new();
    let mut config_info: Option<ConfigInfo> = None;
    let mut key_info: Option<KeyInfo> = None;
    let mut manifest_info: Option<ManifestInfo> = None;
    let mut lane_info: Option<LaneInfo> = None;
    let mut sync_namespace: Option<String> = None;

    if config_file.exists() {
        match config::load_config(&config_file) {
            Ok(stored) => {
                checks.push(check("config", "ok", path_text(&config_file)));
                checks.push(check(
                    "config.namespace",
                    "ok",
                    stored.identify.namespace.clone(),
                ));
                checks.push(check(
                    "config.deviceId",
                    "ok",
                    stored.identify.device_id.clone(),
                ));
                if stored.remote.url.is_empty() {
                    checks.push(check(
                        "config.remoteUrl",
                        "missing",
                        "未写 remote.url（需要 --remote 指定）".to_string(),
                    ));
                } else {
                    checks.push(check("config.remoteUrl", "ok", stored.remote.url.clone()));
                }
                config_info = Some(ConfigInfo {
                    path: path_text(&config_file),
                    namespace: stored.identify.namespace,
                    device_id: stored.identify.device_id,
                    remote_url: stored.remote.url,
                });
            }
            Err(err) => checks.push(check("config", "warn", format!("解析失败: {err}"))),
        }
    } else {
        checks.push(check(
            "config",
            "warn",
            format!(
                "不存在: {}（首次 up/down 会自动生成）",
                config_file.display()
            ),
        ));
    }

    if key_file.exists() {
        match config::load_key(&key_file) {
            Ok(key) => {
                checks.push(check("key", "ok", path_text(&key_file)));
                checks.push(check("key.pubkey", "ok", config::encode_pubkey(&key)));
                checks.push(check(
                    "key.fingerprint",
                    "ok",
                    config::fingerprint(&key),
                ));
                let (mode, mode_ok) = key_mode(&key_file, &mut checks);
                key_info = Some(KeyInfo {
                    path: path_text(&key_file),
                    pubkey: config::encode_pubkey(&key),
                    fingerprint: config::fingerprint(&key),
                    mode,
                    mode_ok,
                });
            }
            Err(err) => checks.push(check("key", "warn", format!("读取失败: {err}"))),
        }
    } else {
        checks.push(check(
            "key",
            "warn",
            format!("不存在: {}", key_file.display()),
        ));
    }

    if let Some(dir) = dir {
        match canonical_dir(dir) {
            Ok(root) => match config::resolve_manifest(&root, cli.sync_config.as_deref()) {
                Ok(manifest) => {
                    checks.push(check("manifest", "ok", plain(&manifest.source)));
                    if let Some(namespace) = &manifest.namespace {
                        checks.push(check("manifest.namespace", "ok", namespace.clone()));
                    }
                    sync_namespace = manifest.namespace.clone();
                    match scan::scan(&root, &manifest, false) {
                        Ok(result) => {
                            checks.push(check(
                                "manifest.scan",
                                "ok",
                                format!("范围内文件 {} 个", result.files.len()),
                            ));
                            manifest_info = Some(ManifestInfo {
                                path: plain(&manifest.source),
                                namespace: manifest.namespace.clone(),
                                files: result.files.len(),
                            });
                        }
                        Err(err) => checks.push(check(
                            "manifest.scan",
                            "warn",
                            format!("扫描失败: {err}"),
                        )),
                    }
                    match DirLock::acquire(&root, true) {
                        Ok(lock) => {
                            drop(lock);
                            checks.push(check("lock", "ok", path_text(&root)));
                        }
                        Err(err) => {
                            checks.push(check("lock", "warn", format!("不可用: {err}")))
                        }
                    }
                }
                Err(err) => checks.push(check("manifest", "warn", format!("解析失败: {err}"))),
            },
            Err(err) => checks.push(check("dir", "warn", format!("不可用: {err}"))),
        }
    }

    if config_file.exists() && key_file.exists() {
        match open(cli, sync_namespace.as_deref(), false) {
            Ok(Opened::Ready(session)) => match session.api.lane_state() {
                Ok(lane) => {
                    checks.push(check(
                        "lane",
                        "ok",
                        format!("head={} lane={}", lane.head, lane.lane),
                    ));
                    lane_info = Some(LaneInfo {
                        head: lane.head,
                        lane: lane.lane,
                    });
                }
                Err(err) => checks.push(check("lane", "warn", format!("{err}"))),
            },
            Ok(Opened::Created(_)) => {}
            Err(err) => checks.push(check("lane", "warn", format!("{err}"))),
        }
    }

    let warnings = checks.iter().filter(|item| item.status == "warn").count();
    output::print(
        cli,
        &ReportResult {
            ok: warnings == 0,
            command: "report",
            warnings,
            checks,
            config: config_info,
            key: key_info,
            manifest: manifest_info,
            lane: lane_info,
        },
    )
}

// ---------------------------------------------------------------- 目录、锁、staging

fn canonical_dir(dir: &Path) -> Result<PathBuf> {
    let root = fs::canonicalize(dir)
        .map_err(|err| Error::io_context(dir, "解析同步目录失败", err))?;
    if !root.is_dir() {
        return Err(Error::usage(format!("{} 不是目录", root.display())));
    }
    if root.parent().is_none() {
        return Err(Error::usage("拒绝对文件系统根目录执行同步"));
    }
    Ok(root)
}

struct DirLock {
    _file: fs::File,
    path: PathBuf,
}

impl DirLock {
    fn acquire(dir: &Path, shared: bool) -> Result<Self> {
        let sync = dir.join(state::SYNC_DIR);
        fs::create_dir_all(&sync)
            .map_err(|err| Error::io_context(&sync, "创建 .sync 目录失败", err))?;
        let path = state::lock_path(dir);
        let file = fs::OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .open(&path)
            .map_err(|err| Error::io_context(&path, "打开锁文件失败", err))?;
        let outcome = if shared {
            file.try_lock_shared()
        } else {
            file.try_lock()
        };
        match outcome {
            Ok(()) => Ok(Self {
                _file: file,
                path,
            }),
            Err(TryLockError::WouldBlock) => Err(Error::usage(format!(
                "目录 {} 正被另一个 syncc 实例占用（{}）",
                dir.display(),
                path.display()
            ))),
            Err(TryLockError::Error(err)) => Err(Error::io_context(&path, "加锁失败", err)),
        }
    }
}

impl std::fmt::Debug for DirLock {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("DirLock").field("path", &self.path).finish()
    }
}

struct Staging {
    path: PathBuf,
}

impl Staging {
    fn new(dir: &Path) -> Result<Self> {
        let path = state::staging_path(dir);
        if path.exists() {
            fs::remove_dir_all(&path)
                .map_err(|err| Error::io_context(&path, "清理 staging 目录失败", err))?;
        }
        fs::create_dir_all(&path)
            .map_err(|err| Error::io_context(&path, "创建 staging 目录失败", err))?;
        Ok(Self { path })
    }

    fn path(&self) -> &Path {
        &self.path
    }
}

impl Drop for Staging {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.path);
    }
}

// ---------------------------------------------------------------- 文件操作

fn stage_file(src: &Path, dst: &Path, mode: u32, mtime: i64) -> Result<(String, i64)> {
    if let Some(parent) = dst.parent() {
        fs::create_dir_all(parent)
            .map_err(|err| Error::io_context(parent, "创建暂存目录失败", err))?;
    }
    let mut input =
        fs::File::open(src).map_err(|err| Error::io_context(src, "打开源文件失败", err))?;
    let mut output =
        fs::File::create(dst).map_err(|err| Error::io_context(dst, "创建暂存文件失败", err))?;
    let mut hasher = Sha256::new();
    let mut total = 0i64;
    let mut buffer = [0u8; 64 * 1024];
    loop {
        let read = input
            .read(&mut buffer)
            .map_err(|err| Error::io_context(src, "读取源文件失败", err))?;
        if read == 0 {
            break;
        }
        hasher.update(&buffer[..read]);
        output
            .write_all(&buffer[..read])
            .map_err(|err| Error::io_context(dst, "写入暂存文件失败", err))?;
        total += read as i64;
    }
    output
        .sync_all()
        .map_err(|err| Error::io_context(dst, "同步暂存文件失败", err))?;
    drop(output);
    set_meta(dst, mode, mtime)?;
    Ok((hex::encode(hasher.finalize()), total))
}

fn set_meta(path: &Path, mode: u32, mtime: i64) -> Result<()> {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(path, fs::Permissions::from_mode(mode & 0o7777))
            .map_err(|err| Error::io_context(path, "设置文件权限失败", err))?;
    }
    // 非 unix 平台没有权限位，mode 只作为协议字段保留。
    #[cfg(not(unix))]
    let _ = mode;
    let time = if mtime > 0 {
        UNIX_EPOCH + Duration::from_millis(mtime as u64)
    } else {
        SystemTime::now()
    };
    let handle = fs::OpenOptions::new()
        .write(true)
        .open(path)
        .map_err(|err| Error::io_context(path, "打开文件失败", err))?;
    let times = fs::FileTimes::new().set_modified(time).set_accessed(time);
    handle
        .set_times(times)
        .map_err(|err| Error::io_context(path, "回写文件时间失败", err))?;
    Ok(())
}

fn link_or_copy(src: &Path, dst: &Path) -> Result<()> {
    if let Some(parent) = dst.parent() {
        fs::create_dir_all(parent)
            .map_err(|err| Error::io_context(parent, "创建暂存目录失败", err))?;
    }
    if fs::hard_link(src, dst).is_ok() {
        return Ok(());
    }
    fs::copy(src, dst).map_err(|err| Error::io_context(dst, "复制到 staging 失败", err))?;
    Ok(())
}

fn download_blob(api: &Api, sha256: &str, dst: &Path, meta: &FileMeta) -> Result<()> {
    if let Some(parent) = dst.parent() {
        fs::create_dir_all(parent)
            .map_err(|err| Error::io_context(parent, "创建暂存目录失败", err))?;
    }
    let temporary = dst.with_file_name(format!(".{sha256}.part"));
    api.download_blob(sha256, &temporary)?;
    let actual = scan::sha256_file(&temporary)?;
    if actual != sha256 {
        let _ = fs::remove_file(&temporary);
        return Err(Error::network(format!("blob {sha256} 下载后校验失败")));
    }
    set_meta(&temporary, meta.mode, meta.mtime)?;
    fs::rename(&temporary, dst)
        .map_err(|err| Error::io_context(dst, "放入 staging 失败", err))?;
    Ok(())
}

fn scoped_target(snapshot: &Snapshot, manifest: &Manifest) -> Result<BTreeMap<String, FileMeta>> {
    let mut target = BTreeMap::new();
    for file in &snapshot.files {
        scan::validate_manifest_path(&file.path).map_err(|reason| {
            Error::usage(format!("远端快照包含非法路径 {:?}: {reason}", file.path))
        })?;
        if !is_sha256(&file.sha256) {
            return Err(Error::usage(format!(
                "远端快照的 sha256 非法: {}",
                file.path
            )));
        }
        if file.size < 0 {
            return Err(Error::usage(format!(
                "远端快照的文件大小非法: {}",
                file.path
            )));
        }
        if !manifest.wants(&file.path) {
            continue;
        }
        if target.insert(file.path.clone(), meta_of(file)).is_some() {
            return Err(Error::usage(format!(
                "远端快照包含重复路径: {}",
                file.path
            )));
        }
    }
    Ok(target)
}

fn meta_of(file: &RemoteFile) -> FileMeta {
    FileMeta {
        sha256: file.sha256.clone(),
        size: file.size,
        mtime: file.mtime,
        mode: file.mode,
    }
}

fn is_sha256(value: &str) -> bool {
    value.len() == 64
        && value
            .bytes()
            .all(|byte| byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte))
}

fn check_busy(dir: &Path) -> Result<()> {
    let root = dir.to_path_buf();
    let sync_dir = dir.join(state::SYNC_DIR);
    let me = std::process::id();
    let mut busy: Vec<(u32, PathBuf)> = Vec::new();

    let entries = match fs::read_dir("/proc") {
        Ok(entries) => entries,
        Err(_) => return Ok(()),
    };
    for entry in entries.flatten() {
        let name = entry.file_name();
        let Some(pid) = name.to_str().and_then(|value| value.parse::<u32>().ok()) else {
            continue;
        };
        if pid == me {
            continue;
        }
        let fd_dir = format!("/proc/{pid}/fd");
        let Ok(handles) = fs::read_dir(&fd_dir) else {
            continue;
        };
        for handle in handles.flatten() {
            let Ok(target) = fs::read_link(handle.path()) else {
                continue;
            };
            if !target.starts_with(&root) || target.starts_with(&sync_dir) {
                continue;
            }
            if let Ok(metadata) = fs::metadata(&target) {
                if metadata.is_file() {
                    busy.push((pid, target));
                }
            }
        }
    }

    if busy.is_empty() {
        return Ok(());
    }
    let mut message = format!("目录 {} 中有文件正被其它进程打开：", dir.display());
    for (pid, path) in busy.iter().take(3) {
        message.push_str(&format!("\n  pid {pid} {}", path.display()));
    }
    if busy.len() > 3 {
        message.push_str(&format!("\n  …… 共 {} 处", busy.len()));
    }
    Err(Error::io(message))
}

fn clear_scope(dir: &Path, manifest: &Manifest) -> Result<()> {
    match manifest.prefixes() {
        None => {
            for entry in fs::read_dir(dir)
                .map_err(|err| Error::io_context(dir, "读取同步目录失败", err))?
            {
                let entry =
                    entry.map_err(|err| Error::io_context(dir, "读取目录项失败", err))?;
                let name = entry.file_name();
                let name = name.to_string_lossy();
                if name == state::SYNC_DIR || name.as_ref() == config::SYNC_FILE {
                    continue;
                }
                remove_path(&entry.path())?;
            }
        }
        Some(prefixes) => {
            let mut roots: Vec<&PathBuf> = Vec::new();
            for prefix in prefixes {
                if roots.iter().any(|root| prefix.starts_with(root)) {
                    continue;
                }
                roots.push(prefix);
            }
            for prefix in roots {
                let target = dir.join(prefix);
                if target.exists() {
                    remove_path(&target)?;
                }
            }
        }
    }
    Ok(())
}

fn remove_path(path: &Path) -> Result<()> {
    let metadata = fs::symlink_metadata(path)
        .map_err(|err| Error::io_context(path, "读取文件状态失败", err))?;
    if metadata.is_dir() {
        fs::remove_dir_all(path).map_err(|err| Error::io_context(path, "删除目录失败", err))
    } else {
        fs::remove_file(path).map_err(|err| Error::io_context(path, "删除文件失败", err))
    }
}

fn move_tree(src: &Path, dst: &Path) -> Result<()> {
    for entry in fs::read_dir(src).map_err(|err| Error::io_context(src, "读取 staging 失败", err))? {
        let entry = entry.map_err(|err| Error::io_context(src, "读取 staging 项失败", err))?;
        let target = dst.join(entry.file_name());
        let file_type = entry
            .file_type()
            .map_err(|err| Error::io_context(&entry.path(), "读取文件类型失败", err))?;
        if file_type.is_dir() {
            fs::create_dir_all(&target)
                .map_err(|err| Error::io_context(&target, "创建目录失败", err))?;
            move_tree(&entry.path(), &target)?;
        } else {
            if let Some(parent) = target.parent() {
                fs::create_dir_all(parent)
                    .map_err(|err| Error::io_context(parent, "创建目录失败", err))?;
            }
            fs::rename(entry.path(), &target)
                .map_err(|err| Error::io_context(&target, "移动文件失败", err))?;
        }
    }
    Ok(())
}

// 保留给未来按需使用：显式 base64 编码私钥种子（测试与 report 复用）。
#[allow(dead_code)]
fn encode_seed(key: &SigningKey) -> String {
    STANDARD.encode(key.to_bytes())
}
