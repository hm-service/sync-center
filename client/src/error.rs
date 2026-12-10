use std::fmt;
use std::path::Path;

/// 客户端错误。变体直接决定退出码，避免在调用点临时拼接。
#[derive(Debug)]
pub enum Error {
    /// 用法或配置错误。
    Usage(String),
    /// 网络或服务端故障。
    Network(String),
    /// 认证失败（401/403）。
    Auth(String),
    /// 协议冲突（409/412）。
    Conflict { message: String, head: Option<u64> },
    /// 本地文件系统错误。
    Io {
        message: String,
        source: Option<std::io::Error>,
    },
}

pub type Result<T> = std::result::Result<T, Error>;

impl Error {
    pub fn usage(message: impl Into<String>) -> Self {
        Self::Usage(message.into())
    }

    pub fn network(message: impl Into<String>) -> Self {
        Self::Network(message.into())
    }

    pub fn auth(message: impl Into<String>) -> Self {
        Self::Auth(message.into())
    }

    pub fn conflict(message: impl Into<String>, head: Option<u64>) -> Self {
        Self::Conflict {
            message: message.into(),
            head,
        }
    }

    pub fn io(message: impl Into<String>) -> Self {
        Self::Io {
            message: message.into(),
            source: None,
        }
    }

    pub fn io_context(path: &Path, action: &str, source: std::io::Error) -> Self {
        Self::Io {
            message: format!("{action}: {}", path.display()),
            source: Some(source),
        }
    }

    pub fn exit_code(&self) -> i32 {
        match self {
            Self::Usage(_) => 2,
            Self::Network(_) => 3,
            Self::Auth(_) => 4,
            Self::Conflict { .. } => 5,
            Self::Io { .. } => 6,
        }
    }

    /// 稳定的错误类别标识，用于 JSON 输出。
    pub fn kind(&self) -> &'static str {
        match self {
            Self::Usage(_) => "usage",
            Self::Network(_) => "network",
            Self::Auth(_) => "auth",
            Self::Conflict { .. } => "conflict",
            Self::Io { .. } => "io",
        }
    }

    /// 不含类别前缀的原始消息。
    pub fn message(&self) -> &str {
        match self {
            Self::Usage(message) | Self::Network(message) | Self::Auth(message) => message,
            Self::Conflict { message, .. } => message,
            Self::Io { message, .. } => message,
        }
    }

    /// 冲突时附带的远端 head。
    pub fn head(&self) -> Option<u64> {
        match self {
            Self::Conflict { head, .. } => *head,
            _ => None,
        }
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Usage(message) => write!(f, "用法/配置错误: {message}"),
            Self::Network(message) => write!(f, "网络错误: {message}"),
            Self::Auth(message) => write!(f, "认证失败: {message}"),
            Self::Conflict { message, head } => {
                write!(f, "冲突: {message}")?;
                if let Some(head) = head {
                    write!(f, "（远端 head {head}）")?;
                }
                Ok(())
            }
            Self::Io { message, source } => match source {
                Some(source) => write!(f, "本地 IO 错误: {message}: {source}"),
                None => write!(f, "本地 IO 错误: {message}"),
            },
        }
    }
}

impl std::error::Error for Error {
    fn source(&self) -> Option<&(dyn std::error::Error + 'static)> {
        match self {
            Self::Io { source: Some(source), .. } => Some(source),
            _ => None,
        }
    }
}

impl From<std::io::Error> for Error {
    fn from(source: std::io::Error) -> Self {
        Self::Io {
            message: "文件操作失败".to_string(),
            source: Some(source),
        }
    }
}

impl From<serde_json::Error> for Error {
    fn from(source: serde_json::Error) -> Self {
        Self::Usage(format!("JSON 解析失败: {source}"))
    }
}

impl From<reqwest::Error> for Error {
    fn from(source: reqwest::Error) -> Self {
        Self::Network(source.to_string())
    }
}
