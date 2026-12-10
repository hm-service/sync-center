use serde::Serialize;

use crate::cli::Cli;
use crate::error::{Error, Result};

/// 输出单个 JSON 对象到 stdout；`--pretty` 时缩进。
pub fn print<T: Serialize>(cli: &Cli, value: &T) -> Result<()> {
    let text = if cli.pretty {
        serde_json::to_string_pretty(value)
    } else {
        serde_json::to_string(value)
    }
    .map_err(|err| Error::usage(format!("序列化输出失败: {err}")))?;
    println!("{text}");
    Ok(())
}

/// 错误也走 JSON，写到 stderr，保持 stdout 只有正常结果。
pub fn error(cli: &Cli, error: &Error) {
    let mut payload = serde_json::json!({
        "ok": false,
        "command": cli.command.name(),
        "error": {
            "kind": error.kind(),
            "message": error.message(),
            "exitCode": error.exit_code(),
        },
    });
    if let Some(head) = error.head() {
        payload["error"]["head"] = head.into();
    }
    let text = if cli.pretty {
        serde_json::to_string_pretty(&payload)
    } else {
        serde_json::to_string(&payload)
    };
    match text {
        Ok(text) => eprintln!("{text}"),
        Err(_) => eprintln!("syncc: {error}"),
    }
}
