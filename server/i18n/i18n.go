// Package i18n 加载界面文案：语言文件是 JSON，后端与前端各一份。
package i18n

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed *.lang
var files embed.FS

// Catalog 是语言码到文案表的映射。
type Catalog struct {
	messages map[string]map[string]string
}

var placeholder = regexp.MustCompile(`\{(\d+)\}`)

// Load 读取全部语言文件；文件名去掉 .lang 后缀即语言码。
func Load() (*Catalog, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	catalog := &Catalog{messages: map[string]map[string]string{}}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lang") {
			continue
		}
		raw, err := files.ReadFile(entry.Name())
		if err != nil {
			return nil, err
		}
		messages := map[string]string{}
		if err := json.Unmarshal(raw, &messages); err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		catalog.messages[strings.TrimSuffix(entry.Name(), ".lang")] = messages
	}
	if len(catalog.messages) == 0 {
		return nil, errors.New("no language files")
	}
	return catalog, nil
}

// Languages 返回已加载的语言码，按字母序。
func (c *Catalog) Languages() []string {
	codes := make([]string, 0, len(c.messages))
	for code := range c.messages {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	return codes
}

// Text 渲染 key 并替换 {0}、{1} 占位符；未知 key 原样返回，缺条目会立刻暴露。
func (c *Catalog) Text(lang, key string, args ...any) string {
	text, ok := c.messages[lang][key]
	if !ok {
		return key
	}
	if len(args) == 0 {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(match string) string {
		index, err := strconv.Atoi(match[1 : len(match)-1])
		if err != nil || index >= len(args) {
			return match
		}
		return fmt.Sprint(args[index])
	})
}
