use std::path::PathBuf;

use clap::{Parser, Subcommand};

#[derive(Debug, Parser)]
#[command(
    name = "syncc",
    version,
    about = "sync-center v2 命令行客户端",
    disable_help_subcommand = true
)]
pub struct Cli {
    /// 覆盖配置中的 remote.url
    #[arg(long, global = true, value_name = "URL")]
    pub remote: Option<String>,

    /// 配置文件；缺省 ~/.config/syncc/config.toml
    #[arg(long, global = true, value_name = "PATH")]
    pub config: Option<PathBuf>,

    /// 私钥文件；缺省与配置文件同目录的 device.key
    #[arg(long = "device-key", global = true, value_name = "PATH")]
    pub device_key: Option<PathBuf>,

    /// 独立同步清单；其中 paths 必须是绝对路径
    #[arg(long, global = true, value_name = "PATH")]
    pub sync_config: Option<PathBuf>,

    /// 缩进输出 JSON
    #[arg(long, global = true)]
    pub pretty: bool,

    #[command(subcommand)]
    pub command: Command,
}

#[derive(Debug, Subcommand)]
pub enum Command {
    /// 生成配置与私钥，打印 deviceId 与公钥
    Init {
        /// 生成配置时使用的 namespace
        #[arg(long, value_name = "NAME")]
        namespace: Option<String>,
        /// 生成配置时使用的 deviceId
        #[arg(long = "deviceId", alias = "device-id", value_name = "ID")]
        device_id: Option<String>,
    },
    /// 上传目录内容并提交快照
    Up {
        /// 同步目录
        dir: PathBuf,
        /// 忽略本地 seq，强制以远端当前 head 为父提交
        #[arg(long)]
        force: bool,
        /// 目标 namespace；缺省为清单或配置中的值
        #[arg(long, value_name = "NAME")]
        namespace: Option<String>,
        /// 目标 deviceId；缺省为配置中的值
        #[arg(long = "deviceId", alias = "device-id", value_name = "ID")]
        device_id: Option<String>,
    },
    /// 下载快照并让目录内容与之一致
    Down {
        /// 同步目录
        dir: PathBuf,
        /// 指定快照序号，缺省为最新
        #[arg(long, value_name = "N")]
        seq: Option<u64>,
        /// 源 namespace；缺省为清单或配置中的值
        #[arg(long, value_name = "NAME")]
        namespace: Option<String>,
        /// 源 deviceId；缺省为配置中的值
        #[arg(long = "deviceId", alias = "device-id", value_name = "ID")]
        device_id: Option<String>,
    },
    /// 报告配置、私钥、清单、锁与连通性
    Report {
        dir: Option<PathBuf>,
        /// namespace；缺省为清单或配置中的值
        #[arg(long, value_name = "NAME")]
        namespace: Option<String>,
        /// deviceId；缺省为配置中的值
        #[arg(long = "deviceId", alias = "device-id", value_name = "ID")]
        device_id: Option<String>,
    },
}

impl Command {
    pub fn name(&self) -> &'static str {
        match self {
            Self::Init { .. } => "init",
            Self::Up { .. } => "up",
            Self::Down { .. } => "down",
            Self::Report { .. } => "report",
        }
    }

    /// 命令上的 namespace 覆盖；down 时表示源车道。
    pub fn namespace(&self) -> Option<&str> {
        match self {
            Self::Init { namespace, .. }
            | Self::Up { namespace, .. }
            | Self::Down { namespace, .. }
            | Self::Report { namespace, .. } => namespace.as_deref(),
        }
    }

    /// 命令上的 deviceId 覆盖；down 时表示源车道。
    pub fn device_id(&self) -> Option<&str> {
        match self {
            Self::Init { device_id, .. }
            | Self::Up { device_id, .. }
            | Self::Down { device_id, .. }
            | Self::Report { device_id, .. } => device_id.as_deref(),
        }
    }
}
