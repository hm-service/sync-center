package api_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"sync-center/server/core"
	"sync-center/server/internal/testenv"
)

func TestSnapshotRoundTrip(t *testing.T) {
	f := testenv.New(t)
	a := f.Ident["a"]
	digest := f.PutBlobAs(a, "notes", "dev-a", []byte("hello"))
	files := []core.File{testenv.File("a.txt", digest, 5)}

	resp, raw := f.CommitAs(a, "notes", "dev-a", 0, 100, files)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("commit: %d %s", resp.StatusCode, raw)
	}

	state := testenv.Decode[struct {
		Head uint64            `json:"head"`
		Tags map[string]uint64 `json:"tags"`
	}](t, f.MustRead(a, "/api/v2/notes/dev-a"))
	if state.Head != 1 || len(state.Tags) != 0 {
		t.Fatalf("lane state = %+v", state)
	}

	snapshot := testenv.Decode[struct {
		Seq   uint64      `json:"seq"`
		Files []core.File `json:"files"`
	}](t, f.MustRead(a, "/api/v2/notes/dev-a/snapshots/1"))
	if snapshot.Seq != 1 || len(snapshot.Files) != 1 || snapshot.Files[0].Path != "a.txt" {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	// 相同内容重复提交是幂等的，不追加快照
	resp, raw = f.CommitAs(a, "notes", "dev-a", 1, 101, files)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("repeat commit: %d %s", resp.StatusCode, raw)
	}

	again := f.PutBlobAs(a, "notes", "dev-a", []byte("hello again"))
	resp, raw = f.CommitAs(a, "notes", "dev-a", 1, 102, []core.File{testenv.File("a.txt", again, 11)})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("second commit: %d %s", resp.StatusCode, raw)
	}
	state = testenv.Decode[struct {
		Head uint64            `json:"head"`
		Tags map[string]uint64 `json:"tags"`
	}](t, f.MustRead(a, "/api/v2/notes/dev-a"))
	if state.Head != 2 {
		t.Fatalf("head = %d, want 2", state.Head)
	}
}

func TestDeviceBinding(t *testing.T) {
	f := testenv.New(t, "a", "b")
	a, b := f.Ident["a"], f.Ident["b"]
	digest := f.PutBlobAs(a, "notes", "dev-a", []byte("hello"))
	files := []core.File{testenv.File("a.txt", digest, 5)}
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 0, 100, files); resp.StatusCode != http.StatusCreated {
		t.Fatalf("commit: %d %s", resp.StatusCode, raw)
	}

	// 另一把钥匙写同一设备：拒绝
	if resp, raw := f.CommitAs(b, "notes", "dev-a", 1, 200, files); resp.StatusCode != http.StatusForbidden ||
		!strings.Contains(string(raw), "DEVICE_OWNED") {
		t.Fatalf("other key commit: %d %s", resp.StatusCode, raw)
	}

	// 读也要求同一把钥匙
	if resp, raw := f.ReadAs(b, http.MethodGet, "/api/v2/notes/dev-a"); resp.StatusCode != http.StatusForbidden ||
		!strings.Contains(string(raw), "DEVICE_OWNED") {
		t.Fatalf("other key read: %d %s", resp.StatusCode, raw)
	}

	// 未绑定的设备按不存在处理
	if resp, raw := f.ReadAs(b, http.MethodGet, "/api/v2/notes/dev-unknown"); resp.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(raw), "LANE_UNKNOWN") {
		t.Fatalf("unknown device read: %d %s", resp.StatusCode, raw)
	}

	// deviceId 全局绑定，换命名空间仍是同一把钥匙
	if resp, raw := f.CommitAs(a, "other", "dev-a", 0, 300, files); resp.StatusCode != http.StatusCreated {
		t.Fatalf("cross namespace commit: %d %s", resp.StatusCode, raw)
	}
}

func TestCommitRejects(t *testing.T) {
	f := testenv.New(t)
	a := f.Ident["a"]
	digest := f.PutBlobAs(a, "notes", "dev-a", []byte("hello"))
	files := []core.File{testenv.File("a.txt", digest, 5)}

	// 空车道忽略旧 parent：换设备或换 namespace 后可以直接推
	resp, raw := f.CommitAs(a, "notes", "dev-a", 5, 100, files)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("empty lane with stale parent: %d %s", resp.StatusCode, raw)
	}
	first := testenv.Decode[struct {
		Seq    uint64 `json:"seq"`
		Parent uint64 `json:"parent"`
	}](t, raw)
	if first.Seq != 1 || first.Parent != 0 {
		t.Fatalf("reset parent = %d, seq = %d; want 0 / 1", first.Parent, first.Seq)
	}

	// 车道已有内容后 parent 必须匹配
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 0, 101, files); resp.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("parent mismatch: %d %s", resp.StatusCode, raw)
	}

	// 内容相同不新增快照，但仍推进 nonce
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 1, 102, files); resp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent commit: %d %s", resp.StatusCode, raw)
	}

	// force 忽略本地 seq，一律以当前 head 为父追加
	other := f.PutBlobAs(a, "notes", "dev-a", []byte("world"))
	forced := []core.File{testenv.File("a.txt", other, 5)}
	resp, raw = f.CommitForce(a, "notes", "dev-a", 0, 150, forced)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("forced commit: %d %s", resp.StatusCode, raw)
	}
	if result := testenv.Decode[struct {
		Seq    uint64 `json:"seq"`
		Parent uint64 `json:"parent"`
	}](t, raw); result.Seq != 2 || result.Parent != 1 {
		t.Fatalf("forced seq = %d, parent = %d; want 2 / 1", result.Seq, result.Parent)
	}

	// nonce 必须递增
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 2, 102, files); resp.StatusCode != http.StatusConflict {
		t.Fatalf("nonce replay: %d %s", resp.StatusCode, raw)
	}

	// 引用不存在的 blob
	missing := strings.Repeat("a", 64)
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 2, 200, []core.File{testenv.File("b.txt", missing, 3)}); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("missing blob: %d %s", resp.StatusCode, raw)
	}
}

func TestSignatureInvalid(t *testing.T) {
	f := testenv.New(t)
	a := f.Ident["a"]
	stamp := time.Now().UnixMilli()
	message := core.ReadMessage("notes", "dev-a", stamp, http.MethodGet, "/api/v2/notes/dev-a")
	req, err := http.NewRequest(http.MethodGet, f.Server.URL+"/api/v2/notes/dev-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Syncc-Pubkey", a.Pub)
	req.Header.Set("X-Syncc-Time", strconv.FormatInt(stamp, 10))
	req.Header.Set("X-Syncc-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(a.Priv, append(message, 'x'))))
	if resp, raw := f.Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d %s", resp.StatusCode, raw)
	}
}
func TestTags(t *testing.T) {
	f := testenv.New(t)
	a := f.Ident["a"]
	first := f.PutBlobAs(a, "notes", "dev-a", []byte("one"))
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 0, 100, []core.File{testenv.File("a.txt", first, 3)}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("commit: %d %s", resp.StatusCode, raw)
	}
	second := f.PutBlobAs(a, "notes", "dev-a", []byte("two"))
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 1, 101, []core.File{testenv.File("a.txt", second, 3)}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("commit: %d %s", resp.StatusCode, raw)
	}

	f.MustLogin()
	tags := func() map[string]uint64 {
		t.Helper()
		return testenv.Decode[struct {
			Lane struct {
				Tags map[string]uint64 `json:"tags"`
			} `json:"lane"`
		}](t, testenv.MustAdmin(t, f, http.MethodGet, "/api/admin/lanes/notes/dev-a", nil)).Lane.Tags
	}
	setTag := func(name string, seq uint64) {
		t.Helper()
		if resp, raw := f.Admin(http.MethodPost, "/api/admin/lanes/notes/dev-a/tags", map[string]any{"name": name, "seq": seq}); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("tag %s#%d: %d %s", name, seq, resp.StatusCode, raw)
		}
	}

	setTag("v1", 1)
	if got := tags(); len(got) != 1 || got["v1"] != 1 {
		t.Fatalf("tags = %+v", got)
	}

	// 单值：同一快照的新标签覆盖旧标签
	setTag("v2", 1)
	if got := tags(); len(got) != 1 || got["v2"] != 1 {
		t.Fatalf("replace tag = %+v", got)
	}

	// 同名标签改指向，旧快照不再带标签
	setTag("v1", 2)
	if got := tags(); len(got) != 2 || got["v1"] != 2 || got["v2"] != 1 {
		t.Fatalf("move tag = %+v", got)
	}

	if resp, raw := f.Admin(http.MethodPost, "/api/admin/lanes/notes/dev-a/tags", map[string]any{"name": "v1", "seq": 9}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("tag missing snapshot: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := f.Admin(http.MethodDelete, "/api/admin/lanes/notes/dev-a/tags/v1", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("untag: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := f.Admin(http.MethodDelete, "/api/admin/lanes/notes/dev-a/tags/v1", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("untag twice: %d %s", resp.StatusCode, raw)
	}
}

func TestAdminFlow(t *testing.T) {
	f := testenv.New(t, "a", "b")
	a, b := f.Ident["a"], f.Ident["b"]
	fa := f.PutBlobAs(a, "notes", "dev-a", []byte("one"))
	if resp, raw := f.CommitAs(a, "notes", "dev-a", 0, 100, []core.File{testenv.File("a.txt", fa, 3)}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("commit a: %d %s", resp.StatusCode, raw)
	}
	fb := f.PutBlobAs(b, "notes", "dev-b", []byte("two"))
	if resp, raw := f.CommitAs(b, "notes", "dev-b", 0, 200, []core.File{testenv.File("b.txt", fb, 3)}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("commit b: %d %s", resp.StatusCode, raw)
	}

	f.MustLogin()
	overview := testenv.Decode[struct {
		Devices   int `json:"devices"`
		Lanes     int `json:"lanes"`
		Snapshots int `json:"snapshots"`
		Blobs     int `json:"blobs"`
	}](t, testenv.MustAdmin(t, f, http.MethodGet, "/api/admin/overview", nil))
	if overview.Devices != 2 || overview.Lanes != 2 || overview.Snapshots != 2 || overview.Blobs != 2 {
		t.Fatalf("overview = %+v", overview)
	}

	devices := testenv.Decode[struct {
		Devices []struct {
			DeviceID string `json:"deviceId"`
			PubKey   string `json:"pubkey"`
			Lanes    int    `json:"lanes"`
		} `json:"devices"`
	}](t, testenv.MustAdmin(t, f, http.MethodGet, "/api/admin/devices", nil))
	if len(devices.Devices) != 2 {
		t.Fatalf("devices = %+v", devices.Devices)
	}
	for _, device := range devices.Devices {
		if device.DeviceID == "dev-a" && device.PubKey != a.Pub {
			t.Fatalf("dev-a pubkey = %q", device.PubKey)
		}
	}

	lanes := testenv.Decode[struct {
		Lanes []struct {
			DeviceID string `json:"deviceId"`
			PubKey   string `json:"pubkey"`
			Head     uint64 `json:"head"`
		} `json:"lanes"`
	}](t, testenv.MustAdmin(t, f, http.MethodGet, "/api/admin/lanes", nil))
	if len(lanes.Lanes) != 2 || lanes.Lanes[0].Head != 1 || lanes.Lanes[0].PubKey == "" {
		t.Fatalf("lanes = %+v", lanes.Lanes)
	}

	if resp, raw := f.Admin(http.MethodPost, "/api/admin/gc", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("gc: %d %s", resp.StatusCode, raw)
	}
}

func TestLogoutRevokes(t *testing.T) {
	f := testenv.New(t)
	f.MustLogin()
	if resp, raw := f.Admin(http.MethodPost, "/api/admin/logout", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: %d %s", resp.StatusCode, raw)
	}
	if resp, _ := f.Admin(http.MethodGet, "/api/admin/overview", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("overview after logout: %d", resp.StatusCode)
	}
}

func TestLanguageNegotiation(t *testing.T) {
	f := testenv.New(t)
	cases := []struct {
		header string
		lang   string
		detail string
	}{
		{"", "zh-cn", "缺少签名请求头"},
		{"zh-CN,zh;q=0.9", "zh-cn", "缺少签名请求头"},
		{"en-US,en;q=0.9", "en-us", "signature headers are required"},
		{"fr-FR", "zh-cn", "缺少签名请求头"},
	}
	for _, tc := range cases {
		req, err := http.NewRequest(http.MethodGet, f.Server.URL+"/api/v2/notes/dev-a", nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.header != "" {
			req.Header.Set("Accept-Language", tc.header)
		}
		resp, raw := f.Do(req)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%q: status = %d", tc.header, resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Language"); got != tc.lang {
			t.Errorf("%q: Content-Language = %q, want %q", tc.header, got, tc.lang)
		}
		if got := resp.Header.Get("Vary"); got != "Accept-Language" {
			t.Errorf("%q: Vary = %q", tc.header, got)
		}
		body := testenv.Decode[struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}](t, raw)
		if body.Code != "SIGNATURE_MISSING" || body.Detail != tc.detail {
			t.Errorf("%q: body = %+v", tc.header, body)
		}
	}
}
