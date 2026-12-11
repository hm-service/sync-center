use std::path::{Path, PathBuf};

pub const SYNC_DIR: &str = ".sync";
pub const LOCK_FILE: &str = "sync.lock";
pub const STAGING_DIR: &str = "staging";

/// 清单中的一个文件条目：内容摘要与落盘所需的元数据。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct FileMeta {
    pub sha256: String,
    pub size: i64,
    pub mtime: i64,
    pub mode: u32,
}

pub fn staging_path(dir: &Path) -> PathBuf {
    dir.join(SYNC_DIR).join(STAGING_DIR)
}

pub fn lock_path(dir: &Path) -> PathBuf {
    dir.join(SYNC_DIR).join(LOCK_FILE)
}
