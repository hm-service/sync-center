package api

import (
	"net/http"
	"testing"

	"sync-center/app"
	"sync-center/core"
)

// 测试共用的口令与 GC 口令，多个测试文件都要用，集中在这里。
const (
	testAuthToken = "panel_token_for_test"
	testGCToken   = "gc_token_for_test"
)

// 不跟随重定向：面板未登录时 /admin 的 302 本身就是被检查的行为。
var client = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// testConfig 只填测试需要的最少字段，各测试再按需覆盖。
func testConfig(t *testing.T) core.Config {
	t.Helper()
	hash, err := core.HashSecret(testAuthToken)
	if err != nil {
		t.Fatalf("hash secret: %v", err)
	}
	return core.Config{
		DataDir:    t.TempDir(),
		AuthHash:   hash,
		SessionKey: []byte("session_signing_key_for_tests_0123456789"),
		MaxAuth:    8,
		MaxAPI:     8,
		MaxStatic:  4,
		Namespaces: []core.Namespace{{Name: "default", Tokens: []string{"sync_default_rw_2026a:rw"}}},
	}
}

// newTestApp 按给定配置建一个应用，失败即终止测试。
func newTestApp(t *testing.T, config core.Config) *app.App {
	t.Helper()
	application, err := app.New(config)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	return application
}
