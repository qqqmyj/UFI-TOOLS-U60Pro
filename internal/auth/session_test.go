package auth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/config"
)

func TestPasswordOnlyModeRequiresLoginSession(t *testing.T) {
	cfg := &config.Config{
		SignSecret:        "test-secret",
		DeviceToken:       "test-device-token",
		LoginTokenEnabled: false,
	}
	sessions := NewSessions()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := Middleware(cfg, sessions)(next)

	withoutSession := signedRequest(t, cfg, http.MethodGet, "/api/private", "")
	withoutSessionResult := httptest.NewRecorder()
	handler.ServeHTTP(withoutSessionResult, withoutSession)
	if withoutSessionResult.Code != http.StatusUnauthorized {
		t.Fatalf("without session status = %d, want %d", withoutSessionResult.Code, http.StatusUnauthorized)
	}

	issueResult := httptest.NewRecorder()
	sessions.Issue(issueResult)
	cookies := issueResult.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("issued cookies = %d, want 1", len(cookies))
	}
	withSession := signedRequest(t, cfg, http.MethodGet, "/api/private", "")
	withSession.AddCookie(cookies[0])
	withSessionResult := httptest.NewRecorder()
	handler.ServeHTTP(withSessionResult, withSession)
	if withSessionResult.Code != http.StatusNoContent {
		t.Fatalf("with session status = %d, want %d", withSessionResult.Code, http.StatusNoContent)
	}
}

func TestPasswordOnlyModeOnlyAllowsLoginHandshake(t *testing.T) {
	cfg := &config.Config{
		SignSecret:        "test-secret",
		DeviceToken:       "test-device-token",
		LoginTokenEnabled: false,
	}
	sessions := NewSessions()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read restored body: %v", err)
			}
			if !strings.Contains(string(body), "goformId=LOGIN") {
				t.Fatalf("restored body = %q", body)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := Middleware(cfg, sessions)(next)

	ldRequest := signedRequest(t, cfg, http.MethodGet, "/api/goform/goform_get_cmd_process?cmd=LD", "")
	ldResult := httptest.NewRecorder()
	handler.ServeHTTP(ldResult, ldRequest)
	if ldResult.Code != http.StatusNoContent {
		t.Fatalf("LD status = %d, want %d", ldResult.Code, http.StatusNoContent)
	}

	loginBody := "goformId=LOGIN&password=hashed-password"
	loginRequest := signedRequest(t, cfg, http.MethodPost, "/api/goform/goform_set_cmd_process", loginBody)
	loginResult := httptest.NewRecorder()
	handler.ServeHTTP(loginResult, loginRequest)
	if loginResult.Code != http.StatusNoContent {
		t.Fatalf("login status = %d, want %d", loginResult.Code, http.StatusNoContent)
	}

	rebootBody := "goformId=REBOOT_DEVICE"
	rebootRequest := signedRequest(t, cfg, http.MethodPost, "/api/goform/goform_set_cmd_process", rebootBody)
	rebootResult := httptest.NewRecorder()
	handler.ServeHTTP(rebootResult, rebootRequest)
	if rebootResult.Code != http.StatusUnauthorized {
		t.Fatalf("non-login status = %d, want %d", rebootResult.Code, http.StatusUnauthorized)
	}
}

func TestSessionRevoke(t *testing.T) {
	sessions := NewSessions()
	issueResult := httptest.NewRecorder()
	sessions.Issue(issueResult)
	cookie := issueResult.Result().Cookies()[0]

	request := httptest.NewRequest(http.MethodGet, "/api/private", nil)
	request.AddCookie(cookie)
	if !sessions.ValidRequest(request) {
		t.Fatal("issued session should be valid")
	}
	sessions.RevokeRequest(httptest.NewRecorder(), request)
	if sessions.ValidRequest(request) {
		t.Fatal("revoked session should be invalid")
	}
}

func signedRequest(t *testing.T, cfg *config.Config, method, target, body string) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	tValue := strconv.FormatInt(time.Now().UnixMilli(), 10)
	request.Header.Set("kano-t", tValue)
	request.Header.Set("kano-sign", Sign(cfg.SignSecret, method, request.URL.EscapedPath(), tValue))
	request.Header.Set("X-Device-Token", cfg.DeviceToken)
	if body != "" {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return request
}
