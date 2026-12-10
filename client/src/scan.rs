use std::collections::BTreeMap;
use std::ffi::OsString;
use std::fs::{self, Metadata};
use std::io::Read;
use std::path::{Component, Path, PathBuf};

use serde::Serialize;
use sha2::{Digest, Sha256};

use crate::config::Manifest;
use crate::error::{Error, Result};
use crate::state::FileMeta;

#[derive(Debug)]
pub struct ScannedFile {
    pub path: String,
    pub meta: FileMeta,
    pub abs: PathBuf,
}

#[derive(Debug, Serialize)]
pub struct Skipped {
    pub path: String,
    pub reason: String,
}

pub struct Scan {
    pub files: Vec<ScannedFile>,
    pub skipped: Vec<Skipped>,
}

/// 按清单扫描目录；`hash` 为 false 时不算 sha256（up 在复制进 staging 时算）。
pub fn scan(root: &Path, manifest: &Manifest, hash: bool) -> Result<Scan> {
    let root = fs::canonicalize(root)
        .map_err(|err| Error::io_context(root, "解析同步目录失败", err))?;
    if !root.is_dir() {
        return Err(Error::usage(format!("{} 不是目录", root.display())));
    }

    let mut out = BTreeMap::new();
    let mut skipped = Vec::new();
    match manifest.prefixes() {
        None => visit(manifest, &root, Path::new(""), &mut out, &mut skipped, hash)?,
        Some(prefixes) => {
            for prefix in prefixes {
                visit(manifest, &root, prefix, &mut out, &mut skipped, hash)?;
            }
        }
    }
    Ok(Scan {
        files: out.into_values().collect(),
        skipped,
    })
}

/// 计算文件的 sha256（小写 hex）。
pub fn sha256_file(path: &Path) -> Result<String> {
    let mut file =
        fs::File::open(path).map_err(|err| Error::io_context(path, "打开文件失败", err))?;
    let mut hasher = Sha256::new();
    let mut buffer = [0u8; 64 * 1024];
    loop {
        let read = file
            .read(&mut buffer)
            .map_err(|err| Error::io_context(path, "读取文件失败", err))?;
        if read == 0 {
            break;
        }
        hasher.update(&buffer[..read]);
    }
    Ok(hex::encode(hasher.finalize()))
}

/// 与服务端 proto.ValidatePath 保持一致。
pub fn validate_manifest_path(path: &str) -> std::result::Result<(), String> {
    if path.is_empty() {
        return Err("路径为空".to_string());
    }
    if path.len() > 1024 {
        return Err("路径超过 1024 字节".to_string());
    }
    if path.starts_with('/') {
        return Err("路径必须是相对路径".to_string());
    }
    if path.contains('\\') {
        return Err("路径必须使用 / 分隔".to_string());
    }
    if path.chars().any(|ch| {
        let code = ch as u32;
        code < 0x20 || code == 0x7f
    }) {
        return Err("路径包含控制字符".to_string());
    }
    if path
        .split('/')
        .any(|segment| segment.is_empty() || segment == "." || segment == "..")
    {
        return Err("路径包含空段或 . / .. 段".to_string());
    }
    Ok(())
}

fn visit(
    manifest: &Manifest,
    root: &Path,
    relative: &Path,
    out: &mut BTreeMap<String, ScannedFile>,
    skipped: &mut Vec<Skipped>,
    hash: bool,
) -> Result<()> {
    let absolute = if relative.as_os_str().is_empty() {
        root.to_path_buf()
    } else {
        root.join(relative)
    };
    let metadata = match fs::symlink_metadata(&absolute) {
        Ok(metadata) => metadata,
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => {
            skipped.push(Skipped {
                path: absolute.display().to_string(),
                reason: "清单路径不存在".to_string(),
            });
            return Ok(());
        }
        Err(err) => return Err(Error::io_context(&absolute, "读取文件状态失败", err)),
    };

    if metadata.file_type().is_symlink() {
        skipped.push(Skipped {
            path: absolute.display().to_string(),
            reason: "符号链接".to_string(),
        });
        return Ok(());
    }

    if metadata.is_dir() {
        let relative = match relative_string(relative) {
            Some(value) => value,
            None => {
                skipped.push(Skipped {
                    path: absolute.display().to_string(),
                    reason: "目录名不是合法 UTF-8".to_string(),
                });
                return Ok(());
            }
        };
        if !relative.is_empty() && manifest.is_excluded(&relative) {
            return Ok(());
        }
        let mut names: Vec<OsString> = Vec::new();
        for entry in fs::read_dir(&absolute)
            .map_err(|err| Error::io_context(&absolute, "读取目录失败", err))?
        {
            let entry = entry.map_err(|err| Error::io_context(&absolute, "读取目录项失败", err))?;
            names.push(entry.file_name());
        }
        names.sort();
        for name in names {
            visit(
                manifest,
                root,
                &relative_path(&relative).join(name),
                out,
                skipped,
                hash,
            )?;
        }
        return Ok(());
    }

    if !metadata.is_file() {
        skipped.push(Skipped {
            path: absolute.display().to_string(),
            reason: "不是普通文件".to_string(),
        });
        return Ok(());
    }

    let relative = match relative_string(relative) {
        Some(value) => value,
        None => {
            skipped.push(Skipped {
                path: absolute.display().to_string(),
                reason: "文件名不是合法 UTF-8".to_string(),
            });
            return Ok(());
        }
    };
    if relative.is_empty() {
        return Ok(());
    }
    if !manifest.wants(&relative) {
        return Ok(());
    }
    if let Err(reason) = validate_manifest_path(&relative) {
        skipped.push(Skipped {
            path: absolute.display().to_string(),
            reason: format!("路径不可同步: {reason}"),
        });
        return Ok(());
    }

    let sha256 = if hash {
        sha256_file(&absolute)?
    } else {
        String::new()
    };
    let meta = FileMeta {
        sha256,
        size: metadata.len() as i64,
        mtime: mtime_ms(&metadata),
        mode: mode_bits(&metadata),
    };
    out.insert(
        relative.clone(),
        ScannedFile {
            path: relative,
            meta,
            abs: absolute,
        },
    );
    Ok(())
}

/// 把相对路径规范化为 / 分隔的 UTF-8 字符串；根目录返回空串。
fn relative_string(relative: &Path) -> Option<String> {
    let mut parts: Vec<String> = Vec::new();
    for component in relative.components() {
        match component {
            Component::Normal(part) => parts.push(part.to_str()?.to_string()),
            Component::CurDir => {}
            Component::ParentDir | Component::RootDir | Component::Prefix(_) => return None,
        }
    }
    Some(parts.join("/"))
}

fn relative_path(value: &str) -> PathBuf {
    if value.is_empty() {
        PathBuf::new()
    } else {
        PathBuf::from(value)
    }
}

fn mtime_ms(metadata: &Metadata) -> i64 {
    match metadata.modified() {
        Ok(time) => match time.duration_since(std::time::UNIX_EPOCH) {
            Ok(duration) => i64::try_from(duration.as_millis()).unwrap_or(i64::MAX),
            Err(_) => 0,
        },
        Err(_) => 0,
    }
}

#[cfg(unix)]
fn mode_bits(metadata: &Metadata) -> u32 {
    use std::os::unix::fs::PermissionsExt;
    metadata.permissions().mode() & 0o7777
}

#[cfg(not(unix))]
fn mode_bits(_metadata: &Metadata) -> u32 {
    0o644
}
