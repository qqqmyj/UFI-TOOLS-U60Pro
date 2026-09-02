package api

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func mkUploadReq(t *testing.T, filename, path string, data []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if path != "" {
		_ = mw.WriteField("path", path)
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(data)
	mw.Close()
	req := httptest.NewRequest("POST", "/api/upload_file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestUploadFileToPath(t *testing.T) {
	dir := t.TempDir()
	w := httptest.NewRecorder()
	(&Deps{}).handleUploadFile(w, mkUploadReq(t, "hello.txt", dir, []byte("hi there")))
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil || string(got) != "hi there" {
		t.Fatalf("file content wrong: %q err=%v", string(got), err)
	}
}

func TestUploadFileTraversalStripped(t *testing.T) {
	dir := t.TempDir()
	// 恶意文件名带路径分量 -> Base 只取末段, 落在目标目录内, 不越界。
	w := httptest.NewRecorder()
	(&Deps{}).handleUploadFile(w, mkUploadReq(t, "../../evil.txt", dir, []byte("x")))
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err != nil {
		t.Fatalf("expected file inside dir, err=%v", err)
	}
	// 不能出现在父目录
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.txt")); err == nil {
		t.Fatal("traversal escaped target dir!")
	}
}

func TestUploadFileRelativePathRejected(t *testing.T) {
	w := httptest.NewRecorder()
	(&Deps{}).handleUploadFile(w, mkUploadReq(t, "a.txt", "relative/dir", []byte("x")))
	if w.Body.String() == "" || w.Code != 200 {
		// writeError 仍返回 200 但 result=failed
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("absolute")) {
		t.Fatalf("expected 'path must be absolute' error, got %s", w.Body.String())
	}
}
