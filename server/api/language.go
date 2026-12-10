package api

import (
	"net/http"
	"strings"
)

const defaultLanguage = "zh-cn"

// language 按 Accept-Language 选择响应语言；未命中支持的语言时用简体中文。
func language(r *http.Request) string {
	for _, item := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ := strings.Cut(item, ";")
		tag = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
		switch {
		case tag == "zh" || strings.HasPrefix(tag, "zh-"):
			return "zh-cn"
		case tag == "en" || strings.HasPrefix(tag, "en-"):
			return "en-us"
		}
	}
	return defaultLanguage
}
