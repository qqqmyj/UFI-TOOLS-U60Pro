// Package webembed 把 UFI-TOOLS 前端静态资源整体嵌入二进制。
//
// 内容来自项目根 `web-page-main/`，由构建脚本在构建前同步到
// 本包目录下 `web-page-main/`（即 internal/webembed/web-page-main/）。
//
// 运行期使用方式：
//
//	fsys, err := webembed.FS()
//	if err != nil { ... }
//	http.Handle("/", http.FileServerFS(fsys))
//
// 这样发布只需要单二进制，不再依赖部署时拷贝前端目录。
package webembed

import (
	"embed"
	"io/fs"
)

// all: 前缀让 _ 与 . 开头的文件（如 .well-known）也被打包。
// 路径 web-page-main 必须相对于 webembed.go 所在目录存在。
//
//go:embed all:web-page-main
var fsys embed.FS

// FS 返回以 web 资源根为顶层的 fs.FS。
//
// 因为 //go:embed 把 web-page-main/ 当目录嵌入，fsys 本身的根是 webembed 自己；
// 这里用 fs.Sub 把根重定位到 web-page-main，便于上层把它当 webroot 使用。
func FS() (fs.FS, error) {
	return fs.Sub(fsys, "web-page-main")
}
