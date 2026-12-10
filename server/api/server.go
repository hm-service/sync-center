// Package api 提供数据面与管理面两组接口。
// 数据面只认 ed25519 签名；管理面只认会话 cookie，两者不共用凭据。
package api

import (
	"crypto/ed25519"
	"crypto/subtle"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"sync-center/server/app"
	"sync-center/server/config"
	"sync-center/server/core"
	"sync-center/server/httpx"
	"sync-center/server/i18n"
)

const (
	headerPubKey    = "X-Syncc-Pubkey"
	headerSignature = "X-Syncc-Signature"
	headerTime      = "X-Syncc-Time"
	headerNonce     = "X-Syncc-Nonce"

	readSkew          = 10 * time.Minute
	gateWait          = 10 * time.Second
	snapshotBodyLimit = 64 << 20
)

var (
	errMissingSignature = core.Fail(401, "SIGNATURE_MISSING", "app.error.signature_missing")
	errSignatureInvalid = core.Fail(401, "SIGNATURE_INVALID", "app.error.signature_invalid")
	errPubkeyInvalid    = core.Fail(401, "PUBKEY_INVALID", "app.error.pubkey_invalid")
	errLaneInvalid      = core.Fail(422, "LANE_INVALID", "app.error.lane_invalid")
	errTimeSkew         = core.Fail(401, "TIME_SKEW", "app.error.time_skew")
	errUnauthorized     = core.Fail(401, "UNAUTHORIZED", "app.error.login_required")
)

type Server struct {
	store    *app.Store
	config   config.Config
	logger   *slog.Logger
	session  *core.Sessions
	static   fs.FS
	mux      *http.ServeMux
	admin    *http.ServeMux
	messages *i18n.Catalog

	apiGate    chan struct{}
	authGate   chan struct{}
	argonGate  chan struct{}
	readyGate  chan struct{}
	staticGate chan struct{}
}

func New(cfg config.Config, st *app.Store, static fs.FS, logger *slog.Logger, messages *i18n.Catalog) *Server {
	s := &Server{
		store:      st,
		config:     cfg,
		logger:     logger,
		session:    core.NewSessions(cfg.SessionKey),
		static:     static,
		messages:   messages,
		apiGate:    make(chan struct{}, cfg.MaxAPI),
		authGate:   make(chan struct{}, cfg.MaxAuth),
		argonGate:  make(chan struct{}, 4),
		readyGate:  make(chan struct{}, 4),
		staticGate: make(chan struct{}, cfg.MaxStatic),
	}
	s.mux = http.NewServeMux()
	s.admin = s.mux
	if cfg.AdminEnabled() {
		s.admin = http.NewServeMux()
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler      { return s.wrap(s.mux) }
func (s *Server) AdminHandler() http.Handler { return s.wrap(s.admin) }

func (s *Server) wrap(mux *http.ServeMux) http.Handler {
	return s.recover(s.log(s.secure(mux)))
}

// route 是一条具体路由：方法、路径模式、该路径支持的完整方法集与处理器。
type route struct {
	method  string
	pattern string
	allow   string
	handler http.Handler
}

func (s *Server) routes() {
	s.register(s.mux, []route{
		{"GET", "/livez", "GET, HEAD", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })},
		{"GET", "/readyz", "GET, HEAD", s.gate(s.readyGate, http.HandlerFunc(s.readyz))},
		{"GET", "/api/v2/{namespace}/{deviceId}", "GET, HEAD", s.gate(s.apiGate, http.HandlerFunc(s.laneState))},
		{"GET", "/api/v2/{namespace}/{deviceId}/snapshots", "GET, HEAD", s.gate(s.apiGate, http.HandlerFunc(s.listSnapshots))},
		{"POST", "/api/v2/{namespace}/{deviceId}/snapshots", "POST", s.gate(s.apiGate, http.HandlerFunc(s.createSnapshot))},
		{"GET", "/api/v2/{namespace}/{deviceId}/snapshots/{seq}", "GET, HEAD", s.gate(s.apiGate, http.HandlerFunc(s.snapshot))},
		{"PUT", "/api/v2/{namespace}/{deviceId}/blobs/{digest}", "PUT", s.gate(s.apiGate, http.HandlerFunc(s.putBlob))},
		{"HEAD", "/api/v2/{namespace}/{deviceId}/blobs/{digest}", "HEAD", s.gate(s.apiGate, http.HandlerFunc(s.headBlob))},
		{"GET", "/api/v2/{namespace}/{deviceId}/blobs/{digest}", "GET, HEAD", s.gate(s.apiGate, http.HandlerFunc(s.getBlob))},
	})
	s.mux.HandleFunc("/api/v2/", s.notFound)

	if s.admin == s.mux {
		s.panelRoutes(s.mux)
		return
	}
	s.mux.HandleFunc("/", s.notFound)
	s.panelRoutes(s.admin)
}

// register 为每条路由加同路径的无方法兜底，方法不匹配时返回 405 而不是落到站点兜底。
func (s *Server) register(mux *http.ServeMux, routes []route) {
	methods := make(map[string]map[string]bool)
	for _, rt := range routes {
		mux.Handle(rt.method+" "+rt.pattern, rt.handler)
		if methods[rt.pattern] == nil {
			methods[rt.pattern] = map[string]bool{}
		}
		for _, method := range strings.Split(rt.allow, ", ") {
			methods[rt.pattern][method] = true
		}
	}
	for pattern, allowed := range methods {
		allow := allowHeader(allowed)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			s.methodNotAllowed(w, r, allow)
		})
	}
}

func allowHeader(methods map[string]bool) string {
	list := make([]string, 0, len(methods))
	for method := range methods {
		list = append(list, method)
	}
	sort.Strings(list)
	return strings.Join(list, ", ")
}

func (s *Server) panelRoutes(mux *http.ServeMux) {
	mux.Handle("/", s.gate(s.staticGate, http.HandlerFunc(s.site)))
	s.register(mux, []route{
		{"POST", "/api/admin/login", "POST", http.HandlerFunc(s.login)},
		{"POST", "/api/admin/logout", "POST", http.HandlerFunc(s.logout)},
		{"GET", "/api/admin/session", "GET, HEAD", http.HandlerFunc(s.sessionState)},
		{"GET", "/api/admin/overview", "GET, HEAD", s.protected(s.overview)},
		{"GET", "/api/admin/devices", "GET, HEAD", s.protected(s.listDevices)},
		{"GET", "/api/admin/lanes", "GET, HEAD", s.protected(s.listLanes)},
		{"GET", "/api/admin/lanes/{namespace}/{deviceId}", "GET, HEAD", s.protected(s.laneDetail)},
		{"GET", "/api/admin/lanes/{namespace}/{deviceId}/snapshots", "GET, HEAD", s.protected(s.adminSnapshots)},
		{"GET", "/api/admin/lanes/{namespace}/{deviceId}/snapshots/{seq}", "GET, HEAD", s.protected(s.adminSnapshot)},
		{"POST", "/api/admin/lanes/{namespace}/{deviceId}/tags", "POST", s.protected(s.tag)},
		{"DELETE", "/api/admin/lanes/{namespace}/{deviceId}/tags/{name}", "DELETE", s.protected(s.untag)},
		{"GET", "/api/admin/blobs", "GET, HEAD", s.protected(s.listBlobs)},
		{"POST", "/api/admin/gc", "POST", s.protected(s.collectGarbage)},
	})
}

// lanePath 读取并校验路径中的 namespace 与 deviceId。
func (s *Server) lanePath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	namespace, deviceID := r.PathValue("namespace"), r.PathValue("deviceId")
	if err := core.ValidName(namespace); err != nil {
		s.fail(w, r, errLaneInvalid)
		return "", "", false
	}
	if err := core.ValidName(deviceID); err != nil {
		s.fail(w, r, errLaneInvalid)
		return "", "", false
	}
	return namespace, deviceID, true
}

// identity 是请求头里公钥的规范化编码；验签与设备绑定都用它。
type identity struct {
	Public ed25519.PublicKey
}

// Encoded 是公钥的规范 base64，用于与设备绑定比较。
func (i identity) Encoded() string { return core.EncodePublicKey(i.Public) }

// authKey 解析 X-Syncc-Pubkey。准入不在这里判断：设备在首次写入时绑定公钥。
func (s *Server) authKey(w http.ResponseWriter, r *http.Request) (identity, bool) {
	encoded := r.Header.Get(headerPubKey)
	if encoded == "" {
		s.fail(w, r, errMissingSignature)
		return identity{}, false
	}
	public, err := core.PublicKey(encoded)
	if err != nil {
		s.fail(w, r, errPubkeyInvalid)
		return identity{}, false
	}
	return identity{Public: public}, true
}

// readAuth 校验读请求签名；签名的 path 用解码后的请求路径。
func (s *Server) readAuth(w http.ResponseWriter, r *http.Request, namespace, deviceID string) (identity, bool) {
	ident, ok := s.authKey(w, r)
	if !ok {
		return identity{}, false
	}
	stamp, signature := r.Header.Get(headerTime), r.Header.Get(headerSignature)
	if stamp == "" || signature == "" {
		s.fail(w, r, errMissingSignature)
		return identity{}, false
	}
	milli, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		s.fail(w, r, errMissingSignature)
		return identity{}, false
	}
	skew := time.Since(time.UnixMilli(milli))
	if skew > readSkew || skew < -readSkew {
		s.fail(w, r, errTimeSkew)
		return identity{}, false
	}
	message := core.ReadMessage(namespace, deviceID, milli, r.Method, r.URL.Path)
	if err := core.Verify(ident.Public, message, signature); err != nil {
		s.fail(w, r, errSignatureInvalid)
		return identity{}, false
	}
	return ident, true
}

// writeAuth 校验写请求签名：nonce 来自请求头，消息由调用方按协议构造。
func (s *Server) writeAuth(w http.ResponseWriter, r *http.Request, nonce uint64, message []byte) (identity, bool) {
	ident, ok := s.authKey(w, r)
	if !ok {
		return identity{}, false
	}
	nonceHeader, signature := r.Header.Get(headerNonce), r.Header.Get(headerSignature)
	if nonceHeader == "" || signature == "" || nonceHeader != strconv.FormatUint(nonce, 10) {
		s.fail(w, r, errMissingSignature)
		return identity{}, false
	}
	if err := core.Verify(ident.Public, message, signature); err != nil {
		s.fail(w, r, errSignatureInvalid)
		return identity{}, false
	}
	return ident, true
}

// requireDevice 用于读路径：设备必须已绑定，且公钥一致。
func (s *Server) requireDevice(w http.ResponseWriter, r *http.Request, deviceID, pubkey string) bool {
	device, ok := s.store.Device(deviceID)
	if !ok {
		s.fail(w, r, app.ErrLaneUnknown)
		return false
	}
	if device.PubKey != pubkey {
		s.fail(w, r, app.ErrDeviceOwned)
		return false
	}
	return true
}

// allowDeviceWrite 用于 blob 上传：未绑定的设备放行，绑定后要求一致。
func (s *Server) allowDeviceWrite(w http.ResponseWriter, r *http.Request, deviceID, pubkey string) bool {
	device, ok := s.store.Device(deviceID)
	if !ok {
		return true
	}
	if device.PubKey != pubkey {
		s.fail(w, r, app.ErrDeviceOwned)
		return false
	}
	return true
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	provided := r.URL.Query().Get("token")
	if subtle.ConstantTimeCompare([]byte(provided), []byte(s.config.ReadyToken)) != 1 {
		s.fail(w, r, core.Fail(401, "READYZ_TOKEN_INVALID", "app.error.readyz_token"))
		return
	}
	if err := s.store.Probe(); err != nil {
		s.logger.Error("readyz probe failed", "error", err)
		s.fail(w, r, core.Fail(503, "UNAVAILABLE", "app.error.unavailable"))
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) site(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.methodNotAllowed(w, r, "GET, HEAD")
		return
	}
	switch {
	case r.URL.Path == "/login" || r.URL.Path == "/" || r.URL.Path == "/system" ||
		r.URL.Path == "/system/blobs" || strings.HasPrefix(r.URL.Path, "/n/"):
		if r.URL.Path != "/login" && !s.authenticated(r) {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		s.page(w, r, "index.html")
	case strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/favicon.svg":
		http.FileServer(http.FS(s.static)).ServeHTTP(w, r)
	default:
		s.notFound(w, r)
	}
}

func (s *Server) page(w http.ResponseWriter, r *http.Request, name string) {
	index, err := fs.ReadFile(s.static, name)
	if err != nil {
		s.logger.Error("read index", "error", err)
		s.fail(w, r, errInternal)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(index)
}

var errInternal = core.Fail(500, "INTERNAL", "app.error.internal")

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, core.Fail(404, "NOT_FOUND", "app.error.not_found"))
}

func (s *Server) methodNotAllowed(w http.ResponseWriter, r *http.Request, allow string) {
	w.Header().Set("Allow", allow)
	s.fail(w, r, core.Fail(405, "METHOD_NOT_ALLOWED", "app.error.method_not_allowed"))
}

// fail 把协议错误原样输出；未知错误一律 500，细节只进日志。
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	httpx.Fail(w, s.logger, r, language(r), s.messages, err)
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
			s.fail(w, r, core.Fail(503, "BUSY", "app.error.busy"))
		}
	})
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

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) ReadFrom(src io.Reader) (int64, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if readerFrom, ok := r.ResponseWriter.(io.ReaderFrom); ok {
		return readerFrom.ReadFrom(src)
	}
	return io.Copy(r.ResponseWriter, src)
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
			"duration_ms", time.Since(started).Milliseconds(),
			"client_ip", httpx.ClientIP(r, s.config.TrustedProxies),
		)
	})
}

const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("Content-Language", language(r))
		w.Header().Set("Vary", "Accept-Language")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				s.logger.Error("panic", "path", r.URL.Path, "value", value)
				s.fail(w, r, errInternal)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
