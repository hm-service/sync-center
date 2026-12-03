package api

import (
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"sync-center/core"
	"sync-center/httpx"
)

const (
	sessionCookie = "session"
	// authReadTimeout 限制读取登录请求体的时间，半开连接不能长期占用登录槽位。
	authReadTimeout = 15 * time.Second
)

type authRequest struct {
	Token string `json:"token"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	// 先读完请求体再取槽位：槽位只该覆盖 argon2 校验，不能由发得慢的客户端占住
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(authReadTimeout))
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var request authRequest
	decodeErr := json.NewDecoder(r.Body).Decode(&request)
	_ = controller.SetReadDeadline(time.Time{})
	if decodeErr != nil {
		// 请求体不合法时没有口令可校验：既不用等恒定时间，也不该留下登录日志
		s.fail(w, r, http.StatusBadRequest, "INVALID_BODY", "error.invalid-body")
		return
	}
	if request.Token == "" {
		// 空口令同样算一次校验：若立即返回，响应时间就成了「口令是否为空」的信道
		s.waitVerification(started)
		s.fail(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "error.invalid-token")
		return
	}

	select {
	case s.authGate <- struct{}{}:
	case <-r.Context().Done():
		return
	case <-time.After(gateWait):
		s.fail(w, r, http.StatusServiceUnavailable, "BUSY", "error.busy")
		return
	}
	s.argonGate <- struct{}{}
	valid := core.VerifySecret(s.app.Config.AuthHash, request.Token)
	<-s.argonGate
	<-s.authGate

	// 恒定耗时的等待放在槽位之外，登录失败不会拖住其他登录
	s.waitVerification(started)
	if !valid {
		// 成功登录不打日志：反过来，日志里出现的就是需要关注的尝试
		s.logger.Warn("login failed", "client_ip", httpx.ClientIP(r, s.app.Config.TrustedProxies))
		s.fail(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "error.invalid-token")
		return
	}

	token, err := s.app.Sessions.Issue()
	if err != nil {
		s.logger.Error("issue session", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "INTERNAL", "error.internal")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int((30 * 24 * time.Hour).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureRequest(r),
	})
	httpx.JSON(w, http.StatusOK, map[string]string{"token": token})
}

// waitVerification 让失败与成功的耗时都不低于一秒，避免用响应时间区分口令。
func (s *Server) waitVerification(started time.Time) {
	minimum := time.Second + time.Duration(rand.Int64N(int64(200*time.Millisecond)))
	if elapsed := time.Since(started); elapsed < minimum {
		time.Sleep(minimum - elapsed)
	}
}

// secureRequest 只在直连对端可信时才采信 X-Forwarded-Proto，否则任何人都能让服务下发 Secure cookie。
func (s *Server) secureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return httpx.Trusted(r, s.app.Config.TrustedProxies) && r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) sessionToken(r *http.Request) string {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return strings.TrimPrefix(header, "Bearer ")
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		return cookie.Value
	}
	return ""
}

func (s *Server) authenticated(r *http.Request) bool {
	token := s.sessionToken(r)
	return token != "" && s.app.Sessions.Valid(token)
}

func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticated(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="sync-center"`)
			s.fail(w, r, http.StatusUnauthorized, "AUTH_REQUIRED", "error.auth-required")
			return
		}
		next.ServeHTTP(w, r)
	})
}
