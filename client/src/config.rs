use std::fs;
use std::io::Write;
use std::path::{Component, Path, PathBuf};

use base64::engine::general_purpose::{STANDARD, STANDARD_NO_PAD};
use base64::Engine;
use ed25519_dalek::SigningKey;
use globset::{Glob, GlobSet, GlobSetBuilder};
use rand::RngCore;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

use crate::error::{Error, Result};
use crate::local::SYNC_DIR;

pub const CONFIG_FILE: &str = "config.toml";
pub const SYNC_FILE: &str = ".syncc.toml";
pub const KEY_FILE: &str = "device.key";

/// 配置文件模型。内容为 TOML：`[remote] url`、`[identify] namespace/device_id`。
#[derive(Debug, Default, Deserialize, Serialize)]
pub struct StoredConfig {
    #[serde(default)]
    pub remote: RemoteSection,
    #[serde(default)]
    pub identify: IdentifySection,
}

#[derive(Debug, Default, Deserialize, Serialize)]
pub struct RemoteSection {
    #[serde(default)]
    pub url: String,
}

#[derive(Debug, Default, Deserialize, Serialize)]
pub struct IdentifySection {
    #[serde(default)]
    pub namespace: String,
    #[serde(default)]
    pub device_id: String,
}

pub fn default_config_path() -> Result<PathBuf> {
    Ok(home_dir()?.join(".config").join("syncc").join(CONFIG_FILE))
}

#[cfg(unix)]
fn home_dir() -> Result<PathBuf> {
    std::env::var_os("HOME")
        .filter(|value| !value.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::usage("无法确定 HOME，请用 --config 指定配置文件"))
}

// Windows 的 "主目录" 依次是 USERPROFILE、HOMEDRIVE + HOMEPATH。
#[cfg(windows)]
fn home_dir() -> Result<PathBuf> {
    if let Some(profile) = std::env::var_os("USERPROFILE").filter(|value| !value.is_empty()) {
        return Ok(PathBuf::from(profile));
    }
    if let (Some(drive), Some(path)) =
        (std::env::var_os("HOMEDRIVE"), std::env::var_os("HOMEPATH"))
    {
        if !drive.is_empty() && !path.is_empty() {
            // "C:" + "\Users\name"：根相对路径会替换当前路径，但保留驱动器前缀。
            let mut home = PathBuf::from(drive);
            home.push(path);
            return Ok(home);
        }
    }
    Err(Error::usage(
        "无法确定用户主目录（USERPROFILE 或 HOMEDRIVE/HOMEPATH），请用 --config 指定配置文件",
    ))
}

pub fn load_config(path: &Path) -> Result<StoredConfig> {
    let text = fs::read_to_string(path)
        .map_err(|err| Error::io_context(path, "读取配置文件失败", err))?;
    toml::from_str(&text)
        .map_err(|err| Error::usage(format!("解析配置 {} 失败: {err}", path.display())))
}

pub fn save_config(path: &Path, config: &StoredConfig) -> Result<()> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)
                .map_err(|err| Error::io_context(parent, "创建配置目录失败", err))?;
        }
    }
    let body = toml::to_string_pretty(config)
        .map_err(|err| Error::usage(format!("序列化配置失败: {err}")))?;
    let data = format!("# syncc 配置（TOML 语法）\n\n{body}");
    write_private(path, data.as_bytes())
}

/// 私钥文件：32 字节 ed25519 种子的 base64，权限 0600。
pub fn load_key(path: &Path) -> Result<SigningKey> {
    let text = fs::read_to_string(path)
        .map_err(|err| Error::io_context(path, "读取私钥失败", err))?;
    let raw = STANDARD
        .decode(text.trim())
        .or_else(|_| STANDARD_NO_PAD.decode(text.trim()))
        .map_err(|_| Error::usage(format!("私钥文件 {} 不是合法 base64", path.display())))?;
    let seed: [u8; 32] = raw.as_slice().try_into().map_err(|_| {
        Error::usage(format!("私钥文件 {} 必须是 32 字节种子", path.display()))
    })?;
    Ok(SigningKey::from_bytes(&seed))
}

pub fn save_key(path: &Path, key: &SigningKey) -> Result<()> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            fs::create_dir_all(parent)
                .map_err(|err| Error::io_context(parent, "创建私钥目录失败", err))?;
        }
    }
    let mut data = STANDARD.encode(key.to_bytes()).into_bytes();
    data.push(b'\n');
    write_private(path, &data)
}

fn write_private(path: &Path, data: &[u8]) -> Result<()> {
    let mut options = fs::OpenOptions::new();
    options.write(true).create(true).truncate(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    let mut handle = options
        .open(path)
        .map_err(|err| Error::io_context(path, "创建文件失败", err))?;
    handle
        .write_all(data)
        .map_err(|err| Error::io_context(path, "写入文件失败", err))?;
    handle
        .sync_all()
        .map_err(|err| Error::io_context(path, "同步文件失败", err))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(path, fs::Permissions::from_mode(0o600))
            .map_err(|err| Error::io_context(path, "设置文件权限失败", err))?;
    }
    Ok(())
}

/// namespace 与 deviceId 共用同一套规范：1-64 个字母、数字或连字符。
pub fn validate_name(kind: &str, value: &str) -> Result<()> {
    if value.is_empty() || value.len() > 64 {
        return Err(Error::usage(format!("{kind} 长度必须为 1-64: {value:?}")));
    }
    if !value
        .bytes()
        .all(|byte| byte.is_ascii_alphanumeric() || byte == b'-')
    {
        return Err(Error::usage(format!(
            "{kind} 只能包含 [A-Za-z0-9-]: {value:?}"
        )));
    }
    Ok(())
}

pub fn generate_device_id() -> String {
    let mut bytes = [0u8; 6];
    let mut rng = rand::rngs::OsRng;
    rng.fill_bytes(&mut bytes);
    format!("device-{}", hex::encode(bytes))
}

pub fn encode_pubkey(key: &SigningKey) -> String {
    STANDARD.encode(key.verifying_key().as_bytes())
}

/// 公钥指纹：sha256 前 8 字节的十六进制，与服务端一致。
pub fn fingerprint(key: &SigningKey) -> String {
    let digest = Sha256::digest(key.verifying_key().as_bytes());
    hex::encode(&digest[..8])
}

#[derive(Debug, Deserialize)]
#[serde(deny_unknown_fields)]
struct SyncFile {
    #[serde(default)]
    paths: Vec<String>,
    #[serde(default)]
    exclude: Vec<String>,
    #[serde(default)]
    strategy: Option<String>,
    #[serde(default)]
    namespace: Option<String>,
}

/// 恢复策略。`update`（缺省）只用 staging 覆盖，`full` 先清空范围内旧内容再部署。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Strategy {
    Full,
    Update,
}

impl Strategy {
    fn parse(value: Option<&str>) -> Result<Self> {
        match value {
            None | Some("update") => Ok(Self::Update),
            Some("full") => Ok(Self::Full),
            Some(other) => Err(Error::usage(format!(
                "strategy 只能是 full 或 update: {other:?}"
            ))),
        }
    }

    pub fn as_str(self) -> &'static str {
        match self {
            Self::Full => "full",
            Self::Update => "update",
        }
    }
}

/// 同步范围。None 表示整个目录。
#[derive(Debug)]
pub enum Scope {
    All,
    Paths(Vec<PathBuf>),
}

pub struct Manifest {
    scope: Scope,
    exclude: GlobSet,
    pub namespace: Option<String>,
    pub strategy: Strategy,
    pub source: String,
}

impl Manifest {
    pub fn in_scope(&self, relative: &str) -> bool {
        match &self.scope {
            Scope::All => true,
            Scope::Paths(paths) => paths.iter().any(|prefix| prefix_matches(prefix, relative)),
        }
    }

    /// `.sync/`、根下的清单与配置中的 glob 命中即排除。
    pub fn is_excluded(&self, relative: &str) -> bool {
        relative == SYNC_FILE
            || relative.split('/').any(|part| part == SYNC_DIR)
            || self.exclude.is_match(relative)
    }

    pub fn wants(&self, relative: &str) -> bool {
        self.in_scope(relative) && !self.is_excluded(relative)
    }

    /// 扫描起点：None 表示整个目录。
    pub fn prefixes(&self) -> Option<&[PathBuf]> {
        match &self.scope {
            Scope::All => None,
            Scope::Paths(paths) => Some(paths),
        }
    }
}

fn prefix_matches(prefix: &Path, relative: &str) -> bool {
    let prefix = prefix.to_string_lossy().replace('\\', "/");
    let prefix = prefix.trim_end_matches('/');
    if prefix.is_empty() {
        return true;
    }
    relative == prefix || relative.starts_with(&format!("{prefix}/"))
}

/// 解析同步清单：优先 --sync-config 指定的独立文件，其次 <dir>/.syncc.toml，最后整目录。
pub fn resolve_manifest(dir: &Path, standalone: Option<&Path>) -> Result<Manifest> {
    let root = fs::canonicalize(dir)
        .map_err(|err| Error::io_context(dir, "解析同步目录失败", err))?;
    if !root.is_dir() {
        return Err(Error::usage(format!("{} 不是目录", dir.display())));
    }

    if let Some(path) = standalone {
        let file = read_sync_file(path)?;
        let mut prefixes = Vec::with_capacity(file.paths.len());
        for spec in &file.paths {
            if spec.trim().is_empty() {
                return Err(Error::usage("独立清单的 paths 不能包含空字符串"));
            }
            let absolute = Path::new(spec);
            if !absolute.is_absolute() {
                return Err(Error::usage(format!(
                    "独立清单的 paths 必须是绝对路径: {spec:?}"
                )));
            }
            let canonical = fs::canonicalize(absolute)
                .map_err(|err| Error::io_context(absolute, "解析清单路径失败", err))?;
            let relative = canonical.strip_prefix(&root).map_err(|_| {
                Error::usage(format!(
                    "独立清单的路径不在同步目录 {} 内: {}",
                    root.display(),
                    canonical.display()
                ))
            })?;
            if relative.as_os_str().is_empty() {
                return Ok(Manifest {
                    scope: Scope::All,
                    exclude: build_exclude(&file.exclude)?,
                    namespace: parse_namespace(file.namespace.as_deref())?,
                    strategy: Strategy::parse(file.strategy.as_deref())?,
                    source: path.display().to_string(),
                });
            }
            prefixes.push(relative.to_path_buf());
        }
        return Ok(Manifest {
            scope: scope_of(prefixes),
            exclude: build_exclude(&file.exclude)?,
            namespace: parse_namespace(file.namespace.as_deref())?,
            strategy: Strategy::parse(file.strategy.as_deref())?,
            source: path.display().to_string(),
        });
    }

    let local = dir.join(SYNC_FILE);
    if !local.exists() {
        let legacy = dir.join(SYNC_DIR).join("sync.toml");
        if legacy.exists() {
            return Err(Error::usage(format!(
                "检测到旧配置 {}，请移动为 {}",
                legacy.display(),
                local.display()
            )));
        }
        return Ok(Manifest {
            scope: Scope::All,
            exclude: build_exclude(&[])?,
            namespace: None,
            strategy: Strategy::Update,
            source: "整目录".to_string(),
        });
    }

    let file = read_sync_file(&local)?;
    let mut prefixes = Vec::with_capacity(file.paths.len());
    for spec in &file.paths {
        if spec.is_empty() {
            return Err(Error::usage(".syncc.toml 的 paths 不能包含空字符串"));
        }
        let path = Path::new(spec);
        if path.is_absolute() {
            return Err(Error::usage(format!(
                "<dir>/.syncc.toml 的 paths 必须是相对路径: {spec:?}"
            )));
        }
        for component in path.components() {
            match component {
                Component::Normal(_) | Component::CurDir => {}
                _ => {
                    return Err(Error::usage(format!(
                        ".syncc.toml 的 paths 不能包含 . 或 .. 等相对段: {spec:?}"
                    )));
                }
            }
        }
        prefixes.push(path.to_path_buf());
    }
    Ok(Manifest {
        scope: scope_of(prefixes),
        exclude: build_exclude(&file.exclude)?,
        namespace: parse_namespace(file.namespace.as_deref())?,
        strategy: Strategy::parse(file.strategy.as_deref())?,
        source: local.display().to_string(),
    })
}

/// 空的 paths 等价于整目录。
fn scope_of(prefixes: Vec<PathBuf>) -> Scope {
    if prefixes.is_empty() {
        Scope::All
    } else {
        Scope::Paths(prefixes)
    }
}

/// 清单里的 namespace：只做格式校验，去空白后原样返回。
fn parse_namespace(value: Option<&str>) -> Result<Option<String>> {
    let Some(raw) = value else {
        return Ok(None);
    };
    let trimmed = raw.trim();
    validate_name(".syncc.toml 的 namespace", trimmed)?;
    Ok(Some(trimmed.to_string()))
}

fn read_sync_file(path: &Path) -> Result<SyncFile> {
    let text = fs::read_to_string(path)
        .map_err(|err| Error::io_context(path, "读取同步清单失败", err))?;
    toml::from_str(&text)
        .map_err(|err| Error::usage(format!("解析同步清单 {} 失败: {err}", path.display())))
}

fn build_exclude(patterns: &[String]) -> Result<GlobSet> {
    let mut builder = GlobSetBuilder::new();
    for pattern in patterns {
        let glob = Glob::new(pattern).map_err(|err| {
            Error::usage(format!("exclude 不是合法 glob {pattern:?}: {err}"))
        })?;
        builder.add(glob);
    }
    builder
        .build()
        .map_err(|err| Error::usage(format!("构造 exclude 失败: {err}")))
}
