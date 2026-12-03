package api

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"sync-center/app"
	"sync-center/core"
	"sync-center/httpx"
	"sync-center/i18n"
)

const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// gateWait 限制请求在并发闸门前排队的时间，避免半开连接无限占位。
// argonSlots 限制同时进行的密钥派生：每次约占 19 MiB，32 路并发会吃掉 600 MiB。
const (
	gateWait   = 10 * time.Second
	argonSlots = 4
)

type Server struct {
	app        *app.App
	mux        *http.ServeMux
	adminMux   *http.ServeMux
	static     fs.FS
	logger     *slog.Logger
	apiGate    chan struct{}
	authGate   chan struct{}
	argonGate  chan struct{}
	staticGate chan struct{}
}

func New(application *app.App, static fs.FS, logger *slog.Logger) *Server {
	server := &Server{
		app:        application,
		static:     static,
		logger:     logger,
		apiGate:    make(chan struct{}, application.Config.MaxAPI),
		authGate:   make(chan struct{}, application.Config.MaxAuth),
		argonGate:  make(chan struct{}, argonSlots),
		staticGate: make(chan struct{}, application.Config.MaxStatic),
	}
	server.mux = http.NewServeMux()
	// 面板没配独立地址时与业务接口共用一个 mux，行为与单监听一致。
	server.adminMux = server.mux
	if application.Config.AdminEnabled() {
		server.adminMux = http.NewServeMux()
	}
	server.routes()
	return server
}

func (s *Server) Handler() http.Handler {
	return s.recover(s.log(s.secure(s.mux)))
}

// AdminHandler 只在管理面板监听独立地址时使用：面板页面、登录与 /admin/api 都在这里。
func (s *Server) AdminHandler() http.Handler {
	return s.recover(s.log(s.secure(s.adminMux)))
}

func (s *Server) routes() {
	s.apiRoutes(s.mux)
	if s.adminMux == s.mux {
		s.panelRoutes(s.mux)
		return
	}
	s.mux.HandleFunc("/", s.notFound)
	s.panelRoutes(s.adminMux)
}

// apiRoutes 是对外提供数据同步的一端：探针与 /v1。
func (s *Server) apiRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", s.livez)
	mux.HandleFunc("/livez", s.methodNotAllowed("GET, HEAD"))

	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("/readyz", s.methodNotAllowed("GET, HEAD"))

	mux.Handle("POST /v1/lease", s.guarded(s.apiGate, http.HandlerFunc(s.createLease)))
	mux.Handle("/v1/lease", s.methodNotAllowed("POST"))

	mux.Handle("POST /v1/lease/{id}/heartbeat", s.guarded(s.apiGate, http.HandlerFunc(s.heartbeat)))
	mux.Handle("/v1/lease/{id}/heartbeat", s.methodNotAllowed("POST"))

	mux.Handle("DELETE /v1/lease/{id}", s.guarded(s.apiGate, http.HandlerFunc(s.releaseLease)))
	mux.Handle("/v1/lease/{id}", s.methodNotAllowed("DELETE"))

	mux.Handle("PUT /v1/blobs/{hash}", s.gate(s.apiGate, http.HandlerFunc(s.putBlob)))
	mux.Handle("HEAD /v1/blobs/{hash}", s.gate(s.apiGate, http.HandlerFunc(s.headBlob)))
	mux.Handle("GET /v1/blobs/{hash}", s.gate(s.apiGate, http.HandlerFunc(s.getBlob)))
	mux.Handle("/v1/blobs/{hash}", s.methodNotAllowed("GET, HEAD, PUT"))

	// 提交与快照内容不参与清理暂停：提交的互斥由 Commit 的 flock 保证，
	// 请求体与响应体的读写也不能握在锁里，否则一个慢客户端就能拖住回收。
	mux.Handle("POST /v1/snapshots", s.gate(s.apiGate, http.HandlerFunc(s.createSnapshot)))
	mux.Handle("GET /v1/snapshots", s.guarded(s.apiGate, http.HandlerFunc(s.listSnapshots)))
	mux.Handle("/v1/snapshots", s.methodNotAllowed("GET, HEAD, POST"))

	mux.Handle("GET /v1/snapshots/{seq}", s.gate(s.apiGate, http.HandlerFunc(s.getSnapshot)))
	mux.Handle("/v1/snapshots/{seq}", s.methodNotAllowed("GET, HEAD"))

	mux.Handle("GET /v1/metadata", s.guarded(s.apiGate, http.HandlerFunc(s.metadata)))
	mux.Handle("/v1/metadata", s.methodNotAllowed("GET, HEAD"))

	mux.HandleFunc("/v1/", s.notFound)
}

// panelRoutes 是管理面板的一端：页面、登录与 /admin/api。
func (s *Server) panelRoutes(mux *http.ServeMux) {
	// 页面与静态资源共用一个兜底，避免 "GET /" 与 "/assets/" 的匹配度互相冲突
	mux.Handle("/", s.gate(s.staticGate, http.HandlerFunc(s.site)))

	// 登录单独限流：槽位在 login 内取（恒定等待也在槽位外），既不挤占 /v1 的配额，
	// 也不让 Argon2 并发堆爆内存；这里不能再套一层 authGate，否则同一个 channel 会被取两次。
	mux.Handle("POST /api/auth", http.HandlerFunc(s.login))
	mux.Handle("/api/auth", s.methodNotAllowed("POST"))

	mux.Handle("GET /admin/api/namespaces", s.protected(s.adminNamespaces))
	mux.Handle("GET /admin/api/namespaces/{name}/snapshots", s.protected(s.adminSnapshots))
	// 快照内容与 blob 下载不参与清理暂停：unlink 之后已打开的文件仍可读完
	mux.Handle("GET /admin/api/namespaces/{name}/snapshots/{seq}", s.gate(s.apiGate, s.requireSession(http.HandlerFunc(s.adminSnapshot))))
	mux.Handle("GET /admin/api/blob/{digest}", s.gate(s.apiGate, s.requireSession(http.HandlerFunc(s.adminBlob))))

	// 运维接口：回收是全局的，只认 GC_TOKEN，所以自己不能被暂停锁包住（TryLock 会拿不到写锁）。
	// GC_TOKEN 为空时不注册，路径落到 404。
	if s.app.Config.GCEnabled() {
		mux.Handle("POST /admin/api/gc", s.gate(s.apiGate, http.HandlerFunc(s.collectGarbage)))
		mux.Handle("/admin/api/gc", s.methodNotAllowed("POST"))
	}
}

func (s *Server) livez(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.app.Config.ReadyToken != "" && r.URL.Query().Get("token") != s.app.Config.ReadyToken {
		s.fail(w, r, http.StatusUnauthorized, "READYZ_TOKEN_INVALID", "error.readyz-token")
		return
	}
	if err := s.app.Snapshots.Probe(); err != nil {
		s.logger.Error("readyz probe failed", "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "UNAVAILABLE", "error.unavailable")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) site(w http.ResponseWriter, r *http.Request) {
	switch {
	// 单页应用：/auth 与 /admin 返回同一份入口，由前端按路径决定渲染哪个视图
	case r.URL.Path == "/auth" || r.URL.Path == "/" || r.URL.Path == "/admin" || r.URL.Path == "/admin/":
		if !allowRead(r.Method) {
			s.methodNotAllowed("GET, HEAD")(w, r)
			return
		}
		if r.URL.Path != "/auth" && !s.authenticated(r) {
			http.Redirect(w, r, "/auth", http.StatusFound)
			return
		}
		s.page(w, r, "index.html")
	case strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/favicon.svg":
		if !allowRead(r.Method) {
			s.methodNotAllowed("GET, HEAD")(w, r)
			return
		}
		// Vite 的产物在 dist/assets/ 下，前缀与目录同名，不需要 StripPrefix
		http.FileServer(http.FS(s.static)).ServeHTTP(w, r)
	default:
		s.notFound(w, r)
	}
}

func allowRead(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

func (s *Server) page(w http.ResponseWriter, r *http.Request, name string) {
	index, err := fs.ReadFile(s.static, name)
	if err != nil {
		s.logger.Error("read index", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "INTERNAL", "error.internal")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(index)
}

// fail 输出本地化后的错误；错误码保持英文，供客户端做分支判断。
// WWW-Authenticate 不在这里设置：只有真正的 Bearer 鉴权才该带它，/readyz 用的是查询参数。
func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, code, key string, args ...any) {
	httpx.Fail(w, status, code, i18n.T(language(r), key, args...))
}

func language(r *http.Request) string {
	return i18n.Parse(r.Header.Get("Accept-Language"))
}

func (s *Server) methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		s.fail(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "error.method-not-allowed")
	}
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, http.StatusNotFound, "NOT_FOUND", "error.not-found")
}

// protected 是面板读取元数据的标准包装：闸门 + 暂停读锁 + 会话校验。
// 任何耗时长或由客户端控制节奏的路径都不要用它，见 guarded 的说明。
func (s *Server) protected(handler http.HandlerFunc) http.Handler {
	return s.guarded(s.apiGate, s.requireSession(handler))
}

// guarded 在并发闸门之后再加一道暂停读锁：清理期间这些请求排队，通常只有毫秒级。
// 只用在读取元数据这类毫秒级的接口上；blob 传输、快照内容与提交请求体的读写都不参与，
// 它们耗时长且由客户端控制节奏，握在锁里会让回收无限期等下去。
func (s *Server) guarded(sem chan struct{}, next http.Handler) http.Handler {
	return s.gate(sem, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.app.Guard.RLock()
		defer s.app.Guard.RUnlock()
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) gate(sem chan struct{}, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			next.ServeHTTP(w, r)
		case <-r.Context().Done():
			return
		case <-time.After(gateWait):
			s.fail(w, r, http.StatusServiceUnavailable, "BUSY", "error.busy")
		}
	})
}

// principal 从 Bearer token 解出 namespace；token 的权限在配置里，运行期只留摘要。
func (s *Server) principal(r *http.Request) (core.Principal, error) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return core.Principal{}, errUnauthorized
	}
	found, ok := s.app.Tokens.Lookup(strings.TrimPrefix(header, "Bearer "))
	if !ok {
		return core.Principal{}, errUnauthorized
	}
	return found, nil
}

var (
	errUnauthorized = errors.New("UNAUTHORIZED")
	errForbidden    = errors.New("FORBIDDEN")
)

func (s *Server) require(w http.ResponseWriter, r *http.Request, write bool) (core.Principal, bool) {
	p, err := s.principal(r)
	if err != nil {
		s.fail(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "error.unauthorized")
		return core.Principal{}, false
	}
	if write && !p.CanWrite {
		s.fail(w, r, http.StatusForbidden, "FORBIDDEN", "error.forbidden")
		return core.Principal{}, false
	}
	return p, true
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(body []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(body)
}

// Unwrap 让 http.ResponseController 能拿到真正的 ResponseWriter（读超时、Flush）。
func (r *recorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// ReadFrom 转发给底层，让 ServeFile 走 sendfile 而不是用户态拷贝。
func (r *recorder) ReadFrom(src io.Reader) (int64, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if readerFrom, ok := r.ResponseWriter.(io.ReaderFrom); ok {
		return readerFrom.ReadFrom(src)
	}
	return io.Copy(r.ResponseWriter, src)
}

func (r *recorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (s *Server) log(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/livez" {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		rec := &recorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		s.logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"client_ip", httpx.ClientIP(r, s.app.Config.TrustedProxies),
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("Content-Language", language(r))
		w.Header().Add("Vary", "Accept-Language")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				s.logger.Error("panic", "path", r.URL.Path, "value", value)
				s.fail(w, r, http.StatusInternalServerError, "INTERNAL", "error.internal")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
