// Package httpx 提供 JSON 响应、请求体解码与客户端地址解析。
package httpx

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"sync-center/server/core"
	"sync-center/server/i18n"
)

// JSON 输出 JSON 响应。
func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// DecodeJSON 限制请求体大小并拒绝未知字段。
func DecodeJSON(w http.ResponseWriter, r *http.Request, limit int64, value any) error {
	body := http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return core.Fail(413, "TOO_LARGE", "app.error.body_too_large")
		}
		return core.Fail(400, "BAD_REQUEST", "app.error.invalid_json")
	}
	return nil
}

// errorBody 是错误响应体：code 是稳定的标识符，detail 是按语言渲染的文案。
type errorBody struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// Fail 按请求语言输出协议错误；未知错误一律 500，细节只进日志。
func Fail(w http.ResponseWriter, logger *slog.Logger, r *http.Request, lang string, catalog *i18n.Catalog, err error) {
	var protocol *core.Error
	if errors.As(err, &protocol) {
		writeError(w, lang, catalog, protocol)
		return
	}
	logger.Error("request failed", "path", r.URL.Path, "error", err)
	writeError(w, lang, catalog, core.Fail(500, "INTERNAL", "app.error.internal"))
}

func writeError(w http.ResponseWriter, lang string, catalog *i18n.Catalog, protocol *core.Error) {
	w.Header().Set("Content-Language", lang)
	w.Header().Set("Vary", "Accept-Language")
	JSON(w, protocol.Status, errorBody{Code: protocol.Code, Detail: catalog.Text(lang, protocol.Key, protocol.Args...)})
}

// ClientIP 返回真实客户端地址：只有对端落在 trusted 内才采信转发头。
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	addr, err := netip.ParseAddr(peer)
	if err != nil || !isTrusted(addr, trusted) {
		return peer
	}
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		parts := strings.Split(forwarded, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
			if err != nil || isTrusted(candidate, trusted) {
				continue
			}
			return candidate.String()
		}
	}
	if real := r.Header.Get("X-Real-IP"); real != "" {
		if candidate, err := netip.ParseAddr(real); err == nil {
			return candidate.String()
		}
	}
	return addr.String()
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
