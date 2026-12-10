// Package proto 定义数据面的线上格式：文件条目、规范化消息与签名校验。
// 服务端与客户端必须对同一套字节串签名，因此这里的拼接规则是协议的一部分。
package core

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// File 是快照中的一个条目。
type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	MTime  int64  `json:"mtime"`
}

// CommitRequest 是 POST /snapshots 的请求体。
type CommitRequest struct {
	Nonce  uint64 `json:"nonce"`
	Parent uint64 `json:"parent"`
	Force  bool   `json:"force"`
	Files  []File `json:"files"`
}

const (
	manifestDomain = "sync-center/v2/manifest"
	blobDomain     = "sync-center/v2/blob"
	readDomain     = "sync-center/v2/read"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// ValidName 校验 namespace 与 deviceId：两者都会进入路径与目录名，
// 限定为字母、数字与连字符，长度 1-64。
func ValidName(name string) error {
	if !namePattern.MatchString(name) {
		return errors.New("must be 1-64 characters of letters, digits and hyphens")
	}
	return nil
}

// Fingerprint 是公钥的短标识：sha256 的前 8 字节，16 个十六进制字符。
// 它只是展示与索引用的短名字，公钥本身才是身份。
func Fingerprint(public ed25519.PublicKey) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:8])
}

// EncodePublicKey 把公钥编码成规范形式，用于比较与存储。
func EncodePublicKey(public ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(public)
}

// Sorted 返回按 path 的 UTF-8 字节序排序的副本，不修改入参。
func Sorted(files []File) []File {
	out := make([]File, len(files))
	copy(out, files)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// ManifestMessage 是写快照的被签名字节串。字段以 \0 分隔，条目以 \n 结尾，
// 因此任意字段内容（path 已禁止控制字符）都不会造成拼接歧义。
func ManifestMessage(namespace, deviceID string, nonce uint64, files []File) []byte {
	var b strings.Builder
	b.WriteString(manifestDomain)
	b.WriteByte(0)
	b.WriteString(namespace)
	b.WriteByte(0)
	b.WriteString(deviceID)
	b.WriteByte(0)
	b.WriteString(strconv.FormatUint(nonce, 10))
	b.WriteByte(0)
	for _, f := range Sorted(files) {
		b.WriteString(f.Path)
		b.WriteByte(0)
		b.WriteString(f.SHA256)
		b.WriteByte(0)
		b.WriteString(strconv.FormatInt(f.Size, 10))
		b.WriteByte(0)
		b.WriteString(strconv.FormatUint(uint64(f.Mode), 10))
		b.WriteByte(0)
		b.WriteString(strconv.FormatInt(f.MTime, 10))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// BlobMessage 是上传 blob 的被签名字节串。
func BlobMessage(namespace, deviceID string, nonce uint64, sha256 string) []byte {
	return []byte(blobDomain + "\x00" + namespace + "\x00" + deviceID + "\x00" +
		strconv.FormatUint(nonce, 10) + "\x00" + sha256)
}

// ReadMessage 是读请求的被签名字节串。读不需要 nonce：内容幂等，
// 重放同一请求得到的响应相同；时间窗只约束有效期。
func ReadMessage(namespace, deviceID string, unixMilli int64, method, path string) []byte {
	return []byte(readDomain + "\x00" + namespace + "\x00" + deviceID + "\x00" +
		strconv.FormatInt(unixMilli, 10) + "\x00" + method + "\x00" + path)
}

// PublicKey 解析 base64 公钥，标准编码与无填充编码都接受。
func PublicKey(encoded string) (ed25519.PublicKey, error) {
	raw, err := decode(encoded)
	if err != nil {
		return nil, fmt.Errorf("public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key must be %d bytes, got %d", ed25519.PublicKeySize, len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

// Verify 校验签名，签名与公钥用同一套 base64 解码规则。
func Verify(public ed25519.PublicKey, message []byte, signature string) error {
	raw, err := decode(signature)
	if err != nil {
		return err
	}
	if len(raw) != ed25519.SignatureSize {
		return fmt.Errorf("signature must be %d bytes, got %d", ed25519.SignatureSize, len(raw))
	}
	if !ed25519.Verify(public, message, raw) {
		return errors.New("signature does not match")
	}
	return nil
}

func decode(text string) ([]byte, error) {
	if raw, err := base64.StdEncoding.DecodeString(text); err == nil {
		return raw, nil
	}
	return base64.RawStdEncoding.DecodeString(text)
}

// ValidatePath 校验 manifest 中的路径：相对、以 / 分隔、无空段与控制字符。
// 服务端不解释路径语义，但必须保证它落进存储时是安全的。
func ValidatePath(path string) error {
	if path == "" {
		return errors.New("path is empty")
	}
	if len(path) > 1024 {
		return errors.New("path is longer than 1024 bytes")
	}
	if strings.HasPrefix(path, "/") {
		return errors.New("path must be relative")
	}
	if strings.ContainsRune(path, '\\') {
		return errors.New("path must use / as separator")
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return errors.New("path contains control characters")
		}
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New("path contains empty or relative segments")
		}
	}
	return nil
}

// ValidateFiles 校验整个条目集合，重复 path 直接拒绝。
func ValidateFiles(files []File) error {
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		if err := ValidatePath(f.Path); err != nil {
			return fmt.Errorf("%q: %w", f.Path, err)
		}
		if _, ok := seen[f.Path]; ok {
			return fmt.Errorf("duplicate path %q", f.Path)
		}
		seen[f.Path] = struct{}{}
		if !isSHA256(f.SHA256) {
			return fmt.Errorf("%q: sha256 must be 64 lowercase hex characters", f.Path)
		}
		if f.Size < 0 {
			return fmt.Errorf("%q: size must not be negative", f.Path)
		}
		if f.Mode&^0o7777 != 0 {
			return fmt.Errorf("%q: mode must be permission bits only", f.Path)
		}
	}
	return nil
}

func isSHA256(text string) bool {
	if len(text) != 64 {
		return false
	}
	for _, r := range text {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
