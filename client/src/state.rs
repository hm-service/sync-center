use std::collections::BTreeMap;
use std::fs;
use std::io::Write;
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

use crate::error::{Error, Result};

pub const SYNC_DIR: &str = ".sync";
pub const STATE_FILE: &str = "state.json";
pub const STATE_TEMP_FILE: &str = "state.json.tmp";
pub const LOCK_FILE: &str = "sync.lock";
pub const STAGING_DIR: &str = "staging";

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct FileMeta {
    pub sha256: String,
    pub size: i64,
    pub mtime: i64,
    pub mode: u32,
}

#[derive(Debug, Serialize, Deserialize)]
pub struct State {
    pub seq: u64,
    pub nonce: u64,
    pub files: BTreeMap<String, FileMeta>,
}

impl State {
    pub fn empty() -> Self {
        Self {
            seq: 0,
            nonce: 0,
            files: BTreeMap::new(),
        }
    }

    /// 先写临时文件再 rename，避免半截状态文件。
    pub fn save(&self, dir: &Path) -> Result<()> {
        let target = state_path(dir);
        let parent = target.parent().expect("state path has parent");
        fs::create_dir_all(parent)
            .map_err(|err| Error::io_context(parent, "创建状态目录失败", err))?;
        let temporary = parent.join(STATE_TEMP_FILE);
        let data = serde_json::to_vec(self)
            .map_err(|err| Error::usage(format!("序列化 state 失败: {err}")))?;

        let mut handle = fs::File::create(&temporary)
            .map_err(|err| Error::io_context(&temporary, "创建临时状态文件失败", err))?;
        handle
            .write_all(&data)
            .map_err(|err| Error::io_context(&temporary, "写入状态文件失败", err))?;
        handle
            .sync_all()
            .map_err(|err| Error::io_context(&temporary, "同步状态文件失败", err))?;
        drop(handle);
        fs::rename(&temporary, &target)
            .map_err(|err| Error::io_context(&target, "替换状态文件失败", err))?;
        Ok(())
    }
}

pub fn state_path(dir: &Path) -> PathBuf {
    dir.join(SYNC_DIR).join(STATE_FILE)
}

pub fn staging_path(dir: &Path) -> PathBuf {
    dir.join(SYNC_DIR).join(STAGING_DIR)
}

pub fn lock_path(dir: &Path) -> PathBuf {
    dir.join(SYNC_DIR).join(LOCK_FILE)
}

pub fn load(dir: &Path) -> Result<State> {
    let path = state_path(dir);
    let text = match fs::read_to_string(&path) {
        Ok(text) => text,
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => {
            return Ok(State::empty());
        }
        Err(err) => return Err(Error::io_context(&path, "读取状态文件失败", err)),
    };
    let state: State = serde_json::from_str(&text)
        .map_err(|err| Error::usage(format!("解析状态文件 {} 失败: {err}", path.display())))?;
    Ok(state)
}
