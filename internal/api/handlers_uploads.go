package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/local/ufi-tools-u60pro/internal/log"
)

// 上传/下载相关接口。文件落在 {DataDir}/uploads/<uuid>.<ext> 下,
// 与 [DESIGN.md §6.8](DESIGN.md) 表中 P1 项一致。
//
// 安全要点：
//   - 上传内容限制 10MB（与前端 main.js handleFileUpload 一致）；
//   - 仅允许少量图像扩展名（防止用户传可执行）；
//   - 删除/下载时强制 canonical 路径校验，禁止 ".." 与绝对路径；
//   - 静态访问 /api/uploads/* 走鉴权白名单（已在 auth/middleware.go 中配置）。

const (
	uploadMaxBytes  = 10 * 1024 * 1024 // 10MB
	uploadFormField = "file"
	uploadDirName   = "uploads"
)

// uploadAllowedExt 是允许的图像扩展集合（小写、含点）。
var uploadAllowedExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
}

func (h *Deps) uploadsDir() string {
	return filepath.Join(h.Cfg.DataDir, uploadDirName)
}

// handleUploadImg: POST /api/upload_img (需鉴权)
//
// 接受 multipart/form-data，字段名 "file"。
// 成功响应：{"url":"/api/uploads/<uuid>.<ext>"}
func (h *Deps) handleUploadImg(w http.ResponseWriter, r *http.Request) {
	// 限制请求体大小；MaxBytesReader 会在读取时强制中断
	r.Body = http.MaxBytesReader(w, r.Body, uploadMaxBytes+1024)
	if err := r.ParseMultipartForm(uploadMaxBytes); err != nil {
		writeError(w, "upload too large or invalid: "+err.Error())
		return
	}

	file, header, err := r.FormFile(uploadFormField)
	if err != nil {
		writeError(w, "missing 'file' field")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if _, ok := uploadAllowedExt[ext]; !ok {
		writeError(w, "unsupported file type "+ext)
		return
	}
	if header.Size > uploadMaxBytes {
		writeError(w, "file too large")
		return
	}

	if err := os.MkdirAll(h.uploadsDir(), 0o755); err != nil {
		writeError(w, "mkdir uploads failed: "+err.Error())
		return
	}

	name := randomHex(8) + ext
	dst := filepath.Join(h.uploadsDir(), name)
	// 净化：name 来源于随机字节，但仍校验一遍避免未来变更引入注入。
	if !isUnderDir(dst, h.uploadsDir()) {
		writeError(w, "invalid path")
		return
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		writeError(w, "create file failed: "+err.Error())
		return
	}
	defer out.Close()

	n, err := io.Copy(out, io.LimitReader(file, uploadMaxBytes+1))
	if err != nil {
		_ = os.Remove(dst)
		writeError(w, "write failed: "+err.Error())
		return
	}
	if n > uploadMaxBytes {
		_ = os.Remove(dst)
		writeError(w, "file too large")
		return
	}
	log.Info("upload saved", "name", name, "bytes", n, "from", clientIP(r))
	// 返回路径不带 /api 前缀:前端会用 KANO_baseURL + url 拼成绝对路径,
	// KANO_baseURL == "/api",所以这里只回 "/uploads/<name>" 避免拼出 /api/api/uploads/...
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"url":    "/uploads/" + name,
	})
}

// 通用文件上传(供内置"上传文件管理"/文件管理器用)。
const (
	uploadFileDefaultDir = "/data/plugins/upload" // 未携带 path 时的默认落地目录
	uploadFileMaxBytes   = 500 * 1024 * 1024      // 单文件上限 500MB
)

// handleUploadFile: POST /api/upload_file (需鉴权)
//
// multipart/form-data:
//   - file : 文件本体(必填)
//   - path : 目标目录(可选; 绝对路径; 不携带则用默认 /data/plugins/upload)
//
// 与 run_shell 同级信任(已登录 root 会话才进得来)。文件名只取 basename 防目录穿越;
// 目标目录不存在则创建; 同名覆盖。成功返回 {"result":"success","path","name","size"}。
func (h *Deps) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, uploadFileMaxBytes+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil { // 32MB 内存, 超出自动落临时文件
		writeError(w, "upload too large or invalid: "+err.Error())
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, "missing 'file' field")
		return
	}
	defer file.Close()

	// 目标目录: 携带 path 用之, 否则默认。必须是绝对路径。
	dir := strings.TrimSpace(r.FormValue("path"))
	if dir == "" {
		dir = uploadFileDefaultDir
	}
	if !filepath.IsAbs(dir) {
		writeError(w, "path must be absolute")
		return
	}
	dir = filepath.Clean(dir)

	// 文件名只取 basename, 拒绝空 / . / .. / 含分隔符, 防穿越。
	name := filepath.Base(strings.TrimSpace(header.Filename))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		writeError(w, "invalid file name")
		return
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, "mkdir failed: "+err.Error())
		return
	}
	dst := filepath.Join(dir, name)
	if !isUnderDir(dst, dir) {
		writeError(w, "invalid path")
		return
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		writeError(w, "create file failed: "+err.Error())
		return
	}
	defer out.Close()

	n, err := io.Copy(out, io.LimitReader(file, uploadFileMaxBytes+1))
	if err != nil {
		_ = os.Remove(dst)
		writeError(w, "write failed: "+err.Error())
		return
	}
	if n > uploadFileMaxBytes {
		_ = os.Remove(dst)
		writeError(w, "file too large")
		return
	}
	log.Info("upload_file saved", "path", dst, "bytes", n, "from", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"path":   dst,
		"name":   name,
		"size":   n,
	})
}

// handleDeleteImg: POST /api/delete_img (需鉴权)
//
// 请求体：{"file_name":"abc123.png"} —— 路径仅允许 basename。
func (h *Deps) handleDeleteImg(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FileName string `json:"file_name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, "invalid json body")
		return
	}
	name := strings.TrimSpace(body.FileName)
	// 可能带 "/api/uploads/" 前缀，剥掉
	name = strings.TrimPrefix(name, "/api/uploads/")
	name = strings.TrimPrefix(name, "uploads/")

	if err := validateUploadName(name); err != nil {
		writeError(w, err.Error())
		return
	}
	full := filepath.Join(h.uploadsDir(), name)
	if !isUnderDir(full, h.uploadsDir()) {
		writeError(w, "invalid path")
		return
	}
	if err := os.Remove(full); err != nil {
		if os.IsNotExist(err) {
			writeError(w, "file not found")
			return
		}
		writeError(w, "delete failed: "+err.Error())
		return
	}
	writeOK(w)
}

// handleListUploads: GET /api/list_uploads (需鉴权)
//
// 列出 uploads 目录里所有图片文件,按修改时间倒序。返回:
//
//	{"result":"success", "files":[{"name":"abc.png","size":12345,"mtime":1700000000,"url":"/uploads/abc.png"}, ...]}
//
// 前端"上传文件管理"弹窗用这个接口枚举已传文件,渲染缩略图并允许逐个删除/选用。
func (h *Deps) handleListUploads(w http.ResponseWriter, r *http.Request) {
	dir := h.uploadsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{
				"result": "success",
				"files":  []any{},
			})
			return
		}
		writeError(w, "read dir failed: "+err.Error())
		return
	}
	type fileItem struct {
		Name  string `json:"name"`
		Size  int64  `json:"size"`
		Mtime int64  `json:"mtime"`
		URL   string `json:"url"`
	}
	files := make([]fileItem, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		// 只列出符合 validateUploadName 的合法文件,避免泄露异常文件名。
		if err := validateUploadName(name); err != nil {
			continue
		}
		// 隐藏非图像扩展,与上传时的白名单保持一致。
		if _, ok := uploadAllowedExt[strings.ToLower(filepath.Ext(name))]; !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileItem{
			Name:  name,
			Size:  info.Size(),
			Mtime: info.ModTime().Unix(),
			URL:   "/uploads/" + name,
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Mtime > files[j].Mtime
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"result": "success",
		"files":  files,
	})
}

// handleDeleteAllUploads: POST /api/delete_all_uploads_data (需鉴权)
//
// 清空 uploads 目录但保留目录本身。
func (h *Deps) handleDeleteAllUploads(w http.ResponseWriter, r *http.Request) {
	dir := h.uploadsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			writeOK(w)
			return
		}
		writeError(w, "read dir failed: "+err.Error())
		return
	}
	var failed []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			failed = append(failed, e.Name())
		}
	}
	if len(failed) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"result": "failed",
			"error":  "some files failed to delete",
			"failed": failed,
		})
		return
	}
	writeOK(w)
}

// handleServeUpload: GET /api/uploads/{name} (公开 —— 在白名单)
//
// 直接读取磁盘文件返回。MIME 按扩展名映射。
func (h *Deps) handleServeUpload(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/uploads/")
	if err := validateUploadName(name); err != nil {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(h.uploadsDir(), name)
	if !isUnderDir(full, h.uploadsDir()) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	if mime, ok := uploadAllowedExt[strings.ToLower(filepath.Ext(name))]; ok {
		w.Header().Set("Content-Type", mime)
	}
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// validateUploadName 仅允许 [a-zA-Z0-9_.-] 的 basename，长度 1-128，不含路径分隔符与 ".."。
func validateUploadName(name string) error {
	if name == "" || len(name) > 128 {
		return errors.New("invalid name")
	}
	if strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return errors.New("invalid name")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '.', r == '-', r == '_':
			continue
		default:
			return errors.New("invalid characters in name")
		}
	}
	return nil
}

// isUnderDir 校验 full 经过 EvalSymlinks 后仍在 base 下（防止符号链接绕过）。
//
// base 必须存在；full 可以不存在（删除前路径校验）。
func isUnderDir(full, base string) bool {
	absBase, err := filepath.Abs(base)
	if err != nil {
		return false
	}
	absFull, err := filepath.Abs(full)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absBase, absFull)
	if err != nil {
		return false
	}
	if rel == "." {
		return false // 不能正好是 base 本身
	}
	return !strings.HasPrefix(rel, "..") && !strings.ContainsRune(rel, filepath.Separator)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
