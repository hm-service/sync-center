// Package config 从环境变量与配置文件读取服务端设置。
// 任何不合法的取值都在启动时拒绝，而不是留到运行期。
package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

type Config struct {
	Host           string
	Port           int
	AdminHost      string
	AdminPort      int
	DataDir        string
	ReadyToken     string
	AdminHash      string
	SessionKey     []byte
	MaxAuth        int
	MaxAPI         int
	MaxStatic      int
	MaxBlob        int64
	GCInterval     time.Duration
	Retain         int
	TrustedProxies []netip.Prefix
}

const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

// Load 读取环境变量与设备声明文件。
func Load() (Config, error) {
	cfg := Config{
		Host:    envOr("HOST", "0.0.0.0"),
		DataDir: envOr("DATA_DIR", "/data"),
	}
	if _, err := netip.ParseAddr(cfg.Host); err != nil {
		return Config{}, fmt.Errorf("HOST must be an IP address, got %q", cfg.Host)
	}
	adminHost, adminPort, err := adminEnv()
	if err != nil {
		return Config{}, err
	}
	cfg.AdminHost, cfg.AdminPort = adminHost, adminPort
	// TZ 为空时沿用运行环境的时区；设了就必须是 Go 认得的地名。
	// 这里只校验、不改 time.Local：Unix 上 Go 自己按 TZ 设定，Windows 上 Go 不读 TZ，
	// 显式赋值需要额外的时区库，不值得。
	if name := os.Getenv("TZ"); name != "" {
		if _, err := time.LoadLocation(name); err != nil {
			return Config{}, fmt.Errorf("TZ is not a valid time zone name %q", name)
		}
	}
	if cfg.Port, err = intEnv("PORT", 8080, 1, 65535); err != nil {
		return Config{}, err
	}
	if cfg.AdminEnabled() && cfg.AdminPort == cfg.Port {
		return Config{}, fmt.Errorf("ADMIN_PORT must differ from PORT, both are %d", cfg.Port)
	}
	if cfg.MaxAuth, err = intEnv("MAX_AUTH_CONCURRENCY", 32, 1, 1<<20); err != nil {
		return Config{}, err
	}
	if cfg.MaxAPI, err = intEnv("MAX_API_CONCURRENCY", 128, 1, 1<<20); err != nil {
		return Config{}, err
	}
	if cfg.MaxStatic, err = intEnv("MAX_STATIC_CONCURRENCY", 64, 1, 1<<20); err != nil {
		return Config{}, err
	}
	gcSeconds, err := intEnv("GC_INTERVAL", 86400, 0, 604800)
	if err != nil {
		return Config{}, err
	}
	cfg.GCInterval = time.Duration(gcSeconds) * time.Second
	if cfg.Retain, err = intEnv("RETAIN_PER_DEVICE", 0, 0, 10000); err != nil {
		return Config{}, err
	}
	if cfg.TrustedProxies, err = prefixEnv("TRUSTED_PROXIES", "127.0.0.1/32,::1/128"); err != nil {
		return Config{}, err
	}
	maxBlob, err := intEnv("MAX_BLOB_BYTES", 268435456, 1, 1<<32-1)
	if err != nil {
		return Config{}, err
	}
	cfg.MaxBlob = int64(maxBlob)

	if cfg.ReadyToken, err = secretEnv("READYZ_TOKEN", 16, 64); err != nil {
		return Config{}, err
	}
	password, err := secretEnv("ADMIN_PASSWORD", 16, 64)
	if err != nil {
		return Config{}, err
	}
	if cfg.AdminHash, err = HashSecret(password); err != nil {
		return Config{}, err
	}
	if cfg.SessionKey, err = sessionKey(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// AdminEnabled 报告管理面是否监听在独立地址上。
func (c Config) AdminEnabled() bool { return c.AdminPort != 0 }

func adminEnv() (string, int, error) {
	host := os.Getenv("ADMIN_HOST")
	portText := os.Getenv("ADMIN_PORT")
	if host == "" && portText == "" {
		return "", 0, nil
	}
	if host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return "", 0, fmt.Errorf("ADMIN_HOST must be an IP address, got %q", host)
		}
	}
	if host == "" || portText == "" {
		return "", 0, fmt.Errorf("ADMIN_HOST and ADMIN_PORT must be set together")
	}
	port, err := intEnv("ADMIN_PORT", 0, 1, 65535)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

// HashSecret 用 Argon2id 生成 PHC 字符串，运行期只保存这个结果。
func HashSecret(secret string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(secret), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifySecret 按常量时间比对口令与 PHC 字符串。
func VerifySecret(encoded, secret string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	var memory, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	actual := argon2.IDKey([]byte(secret), salt, timeCost, memory, threads, uint32(len(expected)))
	return subtle.ConstantTimeCompare(expected, actual) == 1
}

// Digest 返回口令摘要，用于常量时间比较不需要慢哈希的场景。
func Digest(secret string) [sha256.Size]byte { return sha256.Sum256([]byte(secret)) }

func sessionKey() ([]byte, error) {
	value, err := optionalSecretEnv("SESSION_SIGNING_KEY", 32, 64)
	if err != nil {
		return nil, err
	}
	if value != "" {
		return []byte(value), nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate session signing key: %w", err)
	}
	return key, nil
}

func envOr(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}
	return fallback
}

func secretEnv(key string, minLen, maxLen int) (string, error) {
	value := os.Getenv(key)
	if err := checkSecret(key, value, minLen, maxLen); err != nil {
		return "", err
	}
	return value, nil
}

func optionalSecretEnv(key string, minLen, maxLen int) (string, error) {
	value := os.Getenv(key)
	if value == "" {
		return "", nil
	}
	if err := checkSecret(key, value, minLen, maxLen); err != nil {
		return "", err
	}
	return value, nil
}

func checkSecret(key, value string, minLen, maxLen int) error {
	if len(value) < minLen || len(value) > maxLen {
		return fmt.Errorf("%s must be %d-%d characters long", key, minLen, maxLen)
	}
	for _, r := range value {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
		if !valid {
			return fmt.Errorf("%s may only contain letters, digits and underscores", key)
		}
	}
	return nil
}

func prefixEnv(key, fallback string) ([]netip.Prefix, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		raw = fallback
	}
	var prefixes []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("%s must be comma-separated CIDRs, got %q", key, item)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func intEnv(key string, fallback, low, high int) (int, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer, got %q", key, value)
	}
	if parsed < low || parsed > high {
		return 0, fmt.Errorf("%s out of range [%d,%d]: %d", key, low, high, parsed)
	}
	return parsed, nil
}
