package main

import (
	"embed"
	"io/fs"
)

//go:embed all:frontend/dist
var frontendFS embed.FS

// frontend 返回面板构建产物，作为页面与静态资源的根。
func frontend() fs.FS {
	sub, err := fs.Sub(frontendFS, "frontend/dist")
	if err != nil {
		panic(err)
	}
	return sub
}
