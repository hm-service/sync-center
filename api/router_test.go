package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"sync-center/app"
	"sync-center/core"
)

// 面板配了独立地址时，两个监听各管一端：业务端不出现面板路由，面板端不出现 /v1。
func TestAdminSplit(t *testing.T) {
	hash, err := core.HashSecret(testAuthToken)
	if err != nil {
		t.Fatalf("hash secret: %v", err)
	}
	application, err := app.New(core.Config{
		DataDir:    t.TempDir(),
		AuthHash:   hash,
		SessionKey: []byte("session_signing_key_for_tests_0123456789"),
		MaxAuth:    8,
		MaxAPI:     8,
		MaxStatic:  4,
		LeaseTTL:   time.Minute,
		AdminHost:  "127.0.0.1",
		AdminPort:  18099,
		Namespaces: []core.Namespace{{Name: "default", Tokens: []string{"sync_default_rw_2026a:rw"}}},
	})
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := New(application, fstest.MapFS{}, logger)
	public := httptest.NewServer(server.Handler())
	defer public.Close()
	admin := httptest.NewServer(server.AdminHandler())
	defer admin.Close()

	cases := []struct {
		name   string
		base   string
		path   string
		status int
	}{
		{"public keeps /v1", public.URL, "/v1/metadata", http.StatusUnauthorized},
		{"admin has no /v1", admin.URL, "/v1/metadata", http.StatusNotFound},
		{"public drops the panel", public.URL, "/admin", http.StatusNotFound},
		{"admin keeps the panel", admin.URL, "/admin", http.StatusFound},
		{"admin keeps login", admin.URL, "/api/auth", http.StatusMethodNotAllowed},
		{"public drops login", public.URL, "/api/auth", http.StatusNotFound},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			response, err := client.Get(item.base + item.path)
			if err != nil {
				t.Fatalf("GET %s: %v", item.path, err)
			}
			response.Body.Close()
			if response.StatusCode != item.status {
				t.Fatalf("GET %s = %d, want %d", item.path, response.StatusCode, item.status)
			}
		})
	}
}

// 不跟随重定向：面板未登录时 /admin 的 302 本身就是被检查的行为。
var client = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}
