package api

import (
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// StaticHandler 返回基于 fs.FS 的静态文件 handler。
//
// 接受的 fsys 可以是：
//   - embed.FS（通过 fs.Sub 取得子目录）：生产场景，资源已编进二进制；
//   - os.DirFS(...)：开发场景，前端在磁盘可热改;
//   - nil：直接返回 404。
//
// 安全：fs.FS 接口本身禁止 ".." 越界（embed 与 os.DirFS 均如此），
// 加上本函数显式拒绝 ".."、"\x00" 与目录列表，避免目录穿越和目录遍历。
func StaticHandler(fsys fs.FS) http.Handler {
	if fsys == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := r.URL.Path
		if rel == "" || rel == "/" {
			rel = "/index.html"
		}
		if strings.Contains(rel, "\x00") || strings.Contains(rel, "..") {
			http.NotFound(w, r)
			return
		}
		rel = strings.TrimPrefix(rel, "/")
		rel = path.Clean(rel)
		if rel == "." || rel == "" {
			rel = "index.html"
		}

		f, err := fsys.Open(rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()

		st, err := f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}

		// 目录访问 → 回退 index.html
		if st.IsDir() {
			f.Close()
			idxRel := path.Join(rel, "index.html")
			idx, err := fsys.Open(idxRel)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer idx.Close()
			st2, err := idx.Stat()
			if err != nil || st2.IsDir() {
				http.NotFound(w, r)
				return
			}
			setExtraMIME(w, idxRel)
			serveFile(w, r, idx, idxRel, st2.ModTime())
			return
		}

		setExtraMIME(w, rel)
		serveFile(w, r, f, rel, st.ModTime())
	})
}

// serveFile 优先用 http.ServeContent（支持 Range/If-Modified-Since），
// fallback 简单 io.Copy。embed.FS 与 os.DirFS 的文件都实现了 io.ReadSeeker。
func serveFile(w http.ResponseWriter, r *http.Request, f fs.File, name string, modTime time.Time) {
	if seeker, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, path.Base(name), modTime, seeker)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

// setExtraMIME 给少量扩展显式设置 Content-Type，
// 避免某些 musl 环境下 mime.TypeByExtension 不全。
func setExtraMIME(w http.ResponseWriter, p string) {
	switch strings.ToLower(path.Ext(p)) {
	case ".js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	case ".webp":
		w.Header().Set("Content-Type", "image/webp")
	case ".webmanifest":
		w.Header().Set("Content-Type", "application/manifest+json")
	}
}
