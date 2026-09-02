package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/local/ufi-tools-u60pro/internal/config"
)

func TestSetTokenRejectedWhenLoginTokenDisabled(t *testing.T) {
	deps := &Deps{Cfg: &config.Config{LoginTokenEnabled: false}}
	request := httptest.NewRequest(http.MethodPost, "/api/set_token", strings.NewReader(`{"token":"newToken123"}`))
	result := httptest.NewRecorder()

	deps.handleSetToken(result, request)

	if result.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", result.Code, http.StatusForbidden)
	}
	if !strings.Contains(result.Body.String(), "login token is disabled") {
		t.Fatalf("body = %q", result.Body.String())
	}
}

func TestLoginTokenConfigPostPersistsMode(t *testing.T) {
	t.Setenv("UFI_TOOLS_CONFIG", t.TempDir()+"/config.json")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	deps := &Deps{Cfg: cfg}
	request := httptest.NewRequest(http.MethodPost, "/api/login_token/config", strings.NewReader(`{"enabled":false}`))
	result := httptest.NewRecorder()

	deps.handleLoginTokenConfigPost(result, request)

	if result.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", result.Code, http.StatusOK)
	}
	if cfg.LoginTokenEnabled {
		t.Fatal("login token mode should be disabled")
	}
	reloaded, err := config.Load()
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if reloaded.LoginTokenEnabled {
		t.Fatal("persisted login token mode should be disabled")
	}
}
