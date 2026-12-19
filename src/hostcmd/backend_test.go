package hostcmd

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	_ "github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
)

func TestDefaultBackendValidate(t *testing.T) {
	dir := t.TempDir()
	fragment := filepath.Join(dir, "60-managed.caddyfile")
	if err := os.WriteFile(fragment, []byte("app.example.com {\n\treverse_proxy http://127.0.0.1:8080\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainConfig := filepath.Join(dir, "Caddyfile")
	content := "{\n\tadmin localhost:2019\n}\n\nimport " + fragment + "\n"
	if err := os.WriteFile(mainConfig, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	configJSON, err := (DefaultBackend{}).Validate(mainConfig, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(configJSON, []byte("app.example.com")) {
		t.Errorf("adapted config does not contain the fragment's host:\n%s", configJSON)
	}

	if err := os.WriteFile(fragment, []byte("broken.example.com {\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (DefaultBackend{}).Validate(mainConfig, nil); err == nil {
		t.Error("validating a broken fragment did not fail")
	}

	if _, err := (DefaultBackend{}).Validate("", nil); err == nil {
		t.Error("validating without a config file did not fail")
	}
}

func TestDefaultBackendReload(t *testing.T) {
	var gotPath, gotMethod, gotSource, gotAdapter string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		gotSource = r.Header.Get("Caddy-Config-Source-File")
		gotAdapter = r.Header.Get("Caddy-Config-Source-Adapter")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	admin := strings.TrimPrefix(srv.URL, "http://")
	payload := []byte(`{"apps":{}}`)
	if err := (DefaultBackend{}).Reload(admin, "/etc/caddy/Caddyfile", payload); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/load" || gotMethod != http.MethodPost {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotSource != "/etc/caddy/Caddyfile" || gotAdapter != "caddyfile" {
		t.Errorf("source headers = %q/%q", gotSource, gotAdapter)
	}
	if !bytes.Equal(gotBody, payload) {
		t.Errorf("body = %s", gotBody)
	}
}

func TestDefaultBackendReloadError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadRequest)
	}))
	defer srv.Close()

	admin := strings.TrimPrefix(srv.URL, "http://")
	err := (DefaultBackend{}).Reload(admin, "/etc/caddy/Caddyfile", []byte(`{}`))
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("error = %v", err)
	}
}

func TestDefaultBackendValidateCandidate(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "60-managed.caddyfile")
	liveData := []byte("live.example.com {\n\treverse_proxy http://127.0.0.1:8080\n}\n")
	if err := os.WriteFile(live, liveData, 0o644); err != nil {
		t.Fatal(err)
	}
	mainConfig := filepath.Join(dir, "Caddyfile")
	content := "{\n\tadmin localhost:2019\n}\n\nimport " + live + "\n"
	if err := os.WriteFile(mainConfig, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	candidate := []byte("candidate.example.com {\n\treverse_proxy http://127.0.0.1:8081\n}\n")
	body, cleanup, err := stageConfig(mainConfig, live, candidate)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	configJSON, err := (DefaultBackend{}).Validate(mainConfig, body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(configJSON, []byte("candidate.example.com")) {
		t.Errorf("adapted config does not contain the candidate host:\n%s", configJSON)
	}
	if bytes.Contains(configJSON, []byte("live.example.com")) {
		t.Errorf("adapted config still contains the live host:\n%s", configJSON)
	}
	after, err := os.ReadFile(live)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, liveData) {
		t.Error("staging touched the live fragment")
	}
}

func TestDefaultBackendRunningConfig(t *testing.T) {
	want := []byte(`{"apps":{}}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/config/" {
			http.NotFound(w, r)
			return
		}
		w.Write(want)
	}))
	defer srv.Close()

	admin := strings.TrimPrefix(srv.URL, "http://")
	got, err := (DefaultBackend{}).RunningConfig(admin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("running config = %s, want %s", got, want)
	}
}
