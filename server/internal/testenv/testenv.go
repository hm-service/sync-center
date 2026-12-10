// Package testenv 提供测试用的临时实例：临时数据目录、真实 HTTP 链路与现成的设备身份。
package testenv

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"sync-center/server/api"
	"sync-center/server/app"
	"sync-center/server/config"
	"sync-center/server/core"
	"sync-center/server/i18n"
)

// Identity 是测试设备：名字、公钥与私钥。
type Identity struct {
	Name string
	Pub  string
	Priv ed25519.PrivateKey
}

// Fixture 是一个运行中的临时实例。
type Fixture struct {
	T      *testing.T
	Server *httptest.Server
	Client *http.Client
	Store  *app.Store
	Ident  map[string]*Identity
}

// New 启动临时实例；names 是预生成的设备身份，缺省为 a。
func New(t *testing.T, names ...string) *Fixture {
	t.Helper()
	if len(names) == 0 {
		names = []string{"a"}
	}
	dir := t.TempDir()
	identities := make(map[string]*Identity, len(names))
	for _, name := range names {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		identities[name] = &Identity{
			Name: name, Pub: base64.StdEncoding.EncodeToString(pub), Priv: priv,
		}
	}
	hash, err := config.HashSecret("admin-password-0123")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir: dir, MaxAPI: 32, MaxAuth: 8, MaxStatic: 8, MaxBlob: 1 << 20,
		ReadyToken: "ready-token-0123456789",
		SessionKey: []byte("session-key-0123456789-0123456789"),
		AdminHash:  hash,
	}
	st, err := app.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	static := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}}
	messages, err := i18n.Load()
	if err != nil {
		t.Fatal(err)
	}
	handler := api.New(cfg, st, static, logger, messages)
	server := httptest.NewServer(handler.Handler())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	t.Cleanup(func() { _ = st.Close() })
	return &Fixture{T: t, Server: server, Store: st, Ident: identities, Client: &http.Client{Jar: jar}}
}

// Do 发送请求并读完响应体。
func (f *Fixture) Do(request *http.Request) (*http.Response, []byte) {
	f.T.Helper()
	resp, err := f.Client.Do(request)
	if err != nil {
		f.T.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

// ReadAs 以指定设备身份发读请求。
func (f *Fixture) ReadAs(who *Identity, method, path string) (*http.Response, []byte) {
	f.T.Helper()
	stamp := time.Now().UnixMilli()
	namespace, deviceID := laneOf(path)
	message := core.ReadMessage(namespace, deviceID, stamp, method, path)
	req, err := http.NewRequest(method, f.Server.URL+path, nil)
	if err != nil {
		f.T.Fatal(err)
	}
	req.Header.Set("X-Syncc-Pubkey", who.Pub)
	req.Header.Set("X-Syncc-Time", strconv.FormatInt(stamp, 10))
	req.Header.Set("X-Syncc-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(who.Priv, message)))
	return f.Do(req)
}

// WriteAs 以指定设备身份发写请求。
func (f *Fixture) WriteAs(who *Identity, method, path string, nonce uint64, message, body []byte) (*http.Response, []byte) {
	f.T.Helper()
	req, err := http.NewRequest(method, f.Server.URL+path, bytes.NewReader(body))
	if err != nil {
		f.T.Fatal(err)
	}
	req.Header.Set("X-Syncc-Pubkey", who.Pub)
	req.Header.Set("X-Syncc-Nonce", strconv.FormatUint(nonce, 10))
	req.Header.Set("X-Syncc-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(who.Priv, message)))
	return f.Do(req)
}

// laneOf 从 /api/v2/{namespace}/{deviceId}/... 里取出两段，供构造签名消息。
func laneOf(path string) (string, string) {
	rest := strings.TrimPrefix(path, "/api/v2/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

// PutBlobAs 上传 blob 并返回 sha256。
func (f *Fixture) PutBlobAs(who *Identity, namespace, deviceID string, content []byte) string {
	f.T.Helper()
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	nonce := uint64(time.Now().UnixMilli())
	path := "/api/v2/" + namespace + "/" + deviceID + "/blobs/" + digest
	resp, raw := f.WriteAs(who, http.MethodPut, path, nonce, core.BlobMessage(namespace, deviceID, nonce, digest), content)
	if resp.StatusCode != http.StatusNoContent {
		f.T.Fatalf("put blob: %d %s", resp.StatusCode, raw)
	}
	return digest
}

// CommitAs 以非 force 方式提交快照。
func (f *Fixture) CommitAs(who *Identity, namespace, deviceID string, parent, nonce uint64, files []core.File) (*http.Response, []byte) {
	f.T.Helper()
	return f.Commit(who, namespace, deviceID, parent, nonce, files, false)
}

// CommitForce 以 force 方式提交快照。
func (f *Fixture) CommitForce(who *Identity, namespace, deviceID string, parent, nonce uint64, files []core.File) (*http.Response, []byte) {
	f.T.Helper()
	return f.Commit(who, namespace, deviceID, parent, nonce, files, true)
}

// Commit 提交快照。
func (f *Fixture) Commit(who *Identity, namespace, deviceID string, parent, nonce uint64, files []core.File, force bool) (*http.Response, []byte) {
	f.T.Helper()
	body, err := json.Marshal(core.CommitRequest{Nonce: nonce, Parent: parent, Force: force, Files: files})
	if err != nil {
		f.T.Fatal(err)
	}
	path := "/api/v2/" + namespace + "/" + deviceID + "/snapshots"
	return f.WriteAs(who, http.MethodPost, path, nonce, core.ManifestMessage(namespace, deviceID, nonce, files), body)
}

// Login 提交管理面口令。
func (f *Fixture) Login(password string) int {
	f.T.Helper()
	raw, _ := json.Marshal(map[string]string{"password": password})
	req, err := http.NewRequest(http.MethodPost, f.Server.URL+"/api/admin/login", bytes.NewReader(raw))
	if err != nil {
		f.T.Fatal(err)
	}
	resp, _ := f.Do(req)
	return resp.StatusCode
}

// Admin 发送管理面请求。
func (f *Fixture) Admin(method, path string, body any) (*http.Response, []byte) {
	f.T.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			f.T.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, f.Server.URL+path, reader)
	if err != nil {
		f.T.Fatal(err)
	}
	return f.Do(req)
}

// MustLogin 用固定口令登录。
func (f *Fixture) MustLogin() {
	f.T.Helper()
	if status := f.Login("admin-password-0123"); status != http.StatusNoContent {
		f.T.Fatalf("login: %d", status)
	}
}

// MustRead 发读请求并要求 200。
func (f *Fixture) MustRead(who *Identity, path string) []byte {
	f.T.Helper()
	resp, raw := f.ReadAs(who, http.MethodGet, path)
	if resp.StatusCode != http.StatusOK {
		f.T.Fatalf("GET %s: %d %s", path, resp.StatusCode, raw)
	}
	return raw
}

// MustAdmin 发管理面请求并要求 2xx。
func MustAdmin(t *testing.T, f *Fixture, method, path string, body any) []byte {
	t.Helper()
	resp, raw := f.Admin(method, path, body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
	}
	return raw
}

// Decode 把响应体解析为 T。
func Decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return value
}

// File 构造清单条目。
func File(path, digest string, size int64) core.File {
	return core.File{Path: path, SHA256: digest, Size: size, Mode: 0o644, MTime: 1}
}
