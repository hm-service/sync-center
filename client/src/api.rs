use std::collections::BTreeMap;
use std::fs;
use std::path::Path;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use base64::engine::general_purpose::STANDARD;
use base64::Engine;
use ed25519_dalek::{Signer, SigningKey};
use reqwest::blocking::{Body, Client, Response};
use reqwest::{Method, StatusCode};
use serde::{Deserialize, Serialize};

use crate::error::{Error, Result};
use crate::state::FileMeta;

const HEADER_PUBKEY: &str = "X-Syncc-Pubkey";
const HEADER_SIGNATURE: &str = "X-Syncc-Signature";
const HEADER_TIME: &str = "X-Syncc-Time";
const HEADER_NONCE: &str = "X-Syncc-Nonce";

#[derive(Debug, Deserialize)]
pub struct LaneState {
    pub head: u64,
    pub lane: String,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct RemoteFile {
    pub path: String,
    pub sha256: String,
    pub size: i64,
    #[serde(default = "default_mode")]
    pub mode: u32,
    #[serde(default)]
    pub mtime: i64,
}

#[derive(Debug, Deserialize)]
pub struct Snapshot {
    pub seq: u64,
    #[serde(rename = "createdAt")]
    pub created_at: i64,
    pub parent: u64,
    #[serde(rename = "totalBytes")]
    pub total_bytes: i64,
    pub files: Vec<RemoteFile>,
}

#[derive(Debug, Deserialize)]
pub struct CommitResult {
    pub seq: u64,
    /// 服务端实际使用的父序号；空车道会忽略请求里的 parent，重置为 0。
    pub parent: u64,
    #[serde(rename = "createdAt")]
    pub created_at: i64,
}

#[derive(Serialize)]
struct CommitBody {
    nonce: u64,
    parent: u64,
    force: bool,
    files: Vec<CommitFile>,
}

#[derive(Serialize)]
struct CommitFile {
    path: String,
    sha256: String,
    size: i64,
    mode: u32,
    mtime: i64,
}


#[derive(Debug, Deserialize)]
struct ErrorBody {
    code: Option<String>,
    detail: Option<String>,
    head: Option<u64>,
}

pub struct Api {
    client: Client,
    base: String,
    namespace: String,
    device_id: String,
    pubkey: String,
    signing_key: SigningKey,
}

impl Api {
    pub fn new(server: &str, namespace: &str, device_id: &str, signing_key: SigningKey) -> Result<Self> {
        let client = Client::builder()
            .user_agent(concat!("syncc/", env!("CARGO_PKG_VERSION")))
            .connect_timeout(Duration::from_secs(10))
            .timeout(Duration::from_secs(600))
            .build()
            .map_err(|err| Error::network(format!("初始化 HTTP 客户端失败: {err}")))?;
        let pubkey = STANDARD.encode(signing_key.verifying_key().as_bytes());
        Ok(Self {
            client,
            base: server.trim_end_matches('/').to_string(),
            namespace: namespace.to_string(),
            device_id: device_id.to_string(),
            pubkey,
            signing_key,
        })
    }

    /// 车道路径前缀，所有数据面接口都挂在它下面。
    fn lane(&self) -> String {
        format!("/api/v2/{}/{}", self.namespace, self.device_id)
    }

    pub fn lane_state(&self) -> Result<LaneState> {
        let path = self.lane();
        let response = self.read_request("GET", &path, &[])?;
        let response = ensure_success(response, "读取车道状态")?;
        Ok(response.json()?)
    }

    /// `seq` 为 None 时取最新快照；空车道返回 Ok(None)。
    pub fn snapshot(&self, seq: Option<u64>) -> Result<Option<Snapshot>> {
        let path = match seq {
            Some(seq) => format!("{}/snapshots/{}", self.lane(), seq),
            None => format!("{}/snapshots/latest", self.lane()),
        };
        let response = self.read_request("GET", &path, &[])?;
        if response.status() == StatusCode::NOT_FOUND {
            let (status, body) = error_payload(response);
            if body.code.as_deref() == Some("SNAPSHOT_NOT_FOUND") {
                return Ok(None);
            }
            return Err(failure(status, body, "读取快照"));
        }
        let response = ensure_success(response, "读取快照")?;
        Ok(Some(response.json()?))
    }

    pub fn blob_exists(&self, sha256: &str) -> Result<bool> {
        let path = format!("{}/blobs/{}", self.lane(), sha256);
        let response = self.read_request("HEAD", &path, &[])?;
        let status = response.status();
        if status == StatusCode::NOT_FOUND {
            return Ok(false);
        }
        if !status.is_success() {
            let (status, body) = error_payload(response);
            return Err(failure(status, body, "查询 blob"));
        }
        Ok(true)
    }

    pub fn put_blob(&self, sha256: &str, nonce: u64, file: fs::File) -> Result<()> {
        let path = format!("{}/blobs/{}", self.lane(), sha256);
        let message = blob_message(&self.namespace, &self.device_id, nonce, sha256);
        let response =
            self.write_request("PUT", &path, nonce, &message, Body::from(file))?;
        ensure_success(response, "上传 blob")?;
        Ok(())
    }

    pub fn download_blob(&self, sha256: &str, destination: &Path) -> Result<()> {
        let path = format!("{}/blobs/{}", self.lane(), sha256);
        let mut response = self.read_request("GET", &path, &[])?;
        let status = response.status();
        if !status.is_success() {
            let (status, body) = error_payload(response);
            return Err(failure(status, body, "下载 blob"));
        }
        let mut file = fs::File::create(destination)
            .map_err(|err| Error::io_context(destination, "创建 blob 临时文件失败", err))?;
        std::io::copy(&mut response, &mut file)
            .map_err(|err| Error::io_context(destination, "写入 blob 失败", err))?;
        file.sync_all()
            .map_err(|err| Error::io_context(destination, "同步 blob 失败", err))?;
        Ok(())
    }

    pub fn commit(
        &self,
        nonce: u64,
        parent: u64,
        files: &BTreeMap<String, FileMeta>,
        force: bool,
    ) -> Result<CommitResult> {
        let body = CommitBody {
            nonce,
            parent,
            force,
            files: files
                .iter()
                .map(|(path, meta)| CommitFile {
                    path: path.clone(),
                    sha256: meta.sha256.clone(),
                    size: meta.size,
                    mode: meta.mode,
                    mtime: meta.mtime,
                })
                .collect(),
        };
        let payload = serde_json::to_vec(&body)
            .map_err(|err| Error::usage(format!("序列化提交请求失败: {err}")))?;
        let message = manifest_message(&self.namespace, &self.device_id, nonce, files);
        let path = format!("{}/snapshots", self.lane());
        let response =
            self.write_request("POST", &path, nonce, &message, Body::from(payload))?;
        let response = ensure_success(response, "提交快照")?;
        Ok(response.json()?)
    }

    fn read_request(&self, method: &str, path: &str, query: &[(&str, String)]) -> Result<Response> {
        let time = now_ms();
        let message = read_message(&self.namespace, &self.device_id, time, method, path);
        let signature = STANDARD.encode(self.signing_key.sign(&message).to_bytes());
        let request = self
            .client
            .request(method_of(method)?, format!("{}{}", self.base, path))
            .header(HEADER_PUBKEY, self.pubkey.as_str())
            .header(HEADER_TIME, time.to_string())
            .header(HEADER_SIGNATURE, signature);
        let request = if query.is_empty() {
            request
        } else {
            request.query(query)
        };
        request
            .send()
            .map_err(|err| Error::network(format!("{method} {path} 失败: {err}")))
    }

    fn write_request(
        &self,
        method: &str,
        path: &str,
        nonce: u64,
        message: &[u8],
        body: Body,
    ) -> Result<Response> {
        let signature = STANDARD.encode(self.signing_key.sign(message).to_bytes());
        self.client
            .request(method_of(method)?, format!("{}{}", self.base, path))
            .header(HEADER_PUBKEY, self.pubkey.as_str())
            .header(HEADER_NONCE, nonce.to_string())
            .header(HEADER_SIGNATURE, signature)
            .body(body)
            .send()
            .map_err(|err| Error::network(format!("{method} {path} 失败: {err}")))
    }
}

pub struct NonceSource {
    last: u64,
}

impl NonceSource {
    pub fn new(last: u64) -> Self {
        Self { last }
    }

    pub fn next(&mut self) -> u64 {
        let now = u64::try_from(now_ms()).unwrap_or(0);
        self.last = now.max(self.last.saturating_add(1));
        self.last
    }
}

fn default_mode() -> u32 {
    0o644
}

fn now_ms() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .ok()
        .and_then(|duration| i64::try_from(duration.as_millis()).ok())
        .unwrap_or(0)
}

fn method_of(method: &str) -> Result<Method> {
    Method::from_bytes(method.as_bytes())
        .map_err(|_| Error::usage(format!("非法 HTTP 方法 {method}")))
}

fn read_message(namespace: &str, device_id: &str, time: i64, method: &str, path: &str) -> Vec<u8> {
    format!("sync-center/v2/read\0{namespace}\0{device_id}\0{time}\0{method}\0{path}").into_bytes()
}

fn manifest_message(
    namespace: &str,
    device_id: &str,
    nonce: u64,
    files: &BTreeMap<String, FileMeta>,
) -> Vec<u8> {
    let mut out = Vec::new();
    out.extend_from_slice(b"sync-center/v2/manifest\0");
    out.extend_from_slice(namespace.as_bytes());
    out.push(0);
    out.extend_from_slice(device_id.as_bytes());
    out.push(0);
    out.extend_from_slice(nonce.to_string().as_bytes());
    out.push(0);
    for (path, meta) in files {
        out.extend_from_slice(path.as_bytes());
        out.push(0);
        out.extend_from_slice(meta.sha256.as_bytes());
        out.push(0);
        out.extend_from_slice(meta.size.to_string().as_bytes());
        out.push(0);
        out.extend_from_slice(meta.mode.to_string().as_bytes());
        out.push(0);
        out.extend_from_slice(meta.mtime.to_string().as_bytes());
        out.push(b'\n');
    }
    out
}

fn blob_message(namespace: &str, device_id: &str, nonce: u64, sha256: &str) -> Vec<u8> {
    format!("sync-center/v2/blob\0{namespace}\0{device_id}\0{nonce}\0{sha256}").into_bytes()
}


fn ensure_success(response: Response, action: &str) -> Result<Response> {
    if response.status().is_success() {
        return Ok(response);
    }
    let (status, body) = error_payload(response);
    Err(failure(status, body, action))
}

fn error_payload(response: Response) -> (StatusCode, ErrorBody) {
    let status = response.status();
    let text = response.text().unwrap_or_default();
    let body = serde_json::from_str(&text).unwrap_or_else(|_| ErrorBody {
        code: None,
        detail: Some(text.chars().take(300).collect()),
        head: None,
    });
    (status, body)
}

fn failure(status: StatusCode, body: ErrorBody, action: &str) -> Error {
    let ErrorBody { code, detail, head } = body;
    let code = code.unwrap_or_else(|| format!("HTTP {}", status.as_u16()));
    let detail = detail.unwrap_or_default();
    let label = if detail.is_empty() {
        code.clone()
    } else {
        format!("{code}: {detail}")
    };
    let message = format!("{action} 失败（HTTP {}）：{label}", status.as_u16());
    match status.as_u16() {
        401 | 403 => Error::auth(message),
        409 => {
            let hint = match code.as_str() {
                "DEVICE_OWNED" => "；该设备已绑定到另一把公钥",
                "NONCE_REPLAY" => "；本地 nonce 未领先服务端，请检查 .sync/state.json 是否被回滚或复制",
                _ => "",
            };
            Error::conflict(format!("{message}{hint}"), None)
        }
        412 => Error::conflict(
            format!("{message}；本地 seq 与远端 head 不符，请先运行 syncc down <dir> 或加 --force"),
            head,
        ),
        500..=599 => Error::network(message),
        _ => Error::usage(message),
    }
}
