package httpx

import (
	"encoding/json"
	"net/http"
)

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// Fail 输出协议统一的错误体：{"code": "...", "detail": "..."}。
func Fail(w http.ResponseWriter, status int, code, detail string) {
	JSON(w, status, map[string]string{"code": code, "detail": detail})
}
