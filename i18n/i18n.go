package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	ZhCN = "zh-cn"
	EnUS = "en-us"
)

//go:embed zh-cn.lang en-us.lang
var files embed.FS

// 每条文案按语言一份文件；key 缺失时原样返回，便于立刻发现漏配。
var messages = load()

func load() map[string]map[string]string {
	languages := []string{ZhCN, EnUS}
	loaded := make(map[string]map[string]string, len(languages))
	for _, lang := range languages {
		raw, err := files.ReadFile(lang + ".lang")
		if err != nil {
			panic(fmt.Sprintf("i18n: read %s.lang: %v", lang, err))
		}
		var table map[string]string
		if err := json.Unmarshal(raw, &table); err != nil {
			panic(fmt.Sprintf("i18n: parse %s.lang: %v", lang, err))
		}
		loaded[lang] = table
	}
	return loaded
}

// T 取本地化文案；未知 key 原样返回，缺失配置会直接出现在界面上。
func T(lang, key string, args ...any) string {
	text, ok := messages[lang][key]
	if !ok {
		return key
	}
	if len(args) > 0 {
		text = fmt.Sprintf(text, args...)
	}
	return text
}

// Parse 从 Accept-Language 里挑出支持的语言，认不出时回退到英文。
func Parse(header string) string {
	for part := range strings.SplitSeq(header, ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		switch {
		case strings.HasPrefix(tag, "zh"):
			return ZhCN
		case strings.HasPrefix(tag, "en"):
			return EnUS
		}
	}
	return EnUS
}
