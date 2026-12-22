// Package webui 把手机 H5 的构建产物嵌入服务端二进制。
//
// 构建流程会把 H5 产物写入 dist/ 目录；仓库里保留一个占位 dist/index.html，
// 以便未构建 H5 时 go build ./server/... 仍然可以通过。
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

// Dist 返回去掉 dist/ 前缀后的静态资源文件系统（根目录即 index.html 所在目录）。
func Dist() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		// dist 由 go:embed 保证存在，这里只可能因编译期约束被破坏，直接 panic 暴露问题。
		panic("webui: 读取内嵌 dist 目录失败: " + err.Error())
	}
	return sub
}
