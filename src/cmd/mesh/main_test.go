package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func fixturePath() string {
	return filepath.Join("..", "..", "hostcfg", "testdata", "50-mesh.caddyfile")
}

func copyFixture(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(fixturePath())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "50-mesh.caddyfile")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestList(t *testing.T) {
	code, stdout, stderr := runCLI(t, "", "service", "list", "--file", fixturePath())
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	for _, want := range []string{
		"notes.mesh.homelabb.cc -> http://127.0.0.1:46549",
		"unifi.mesh.homelabb.cc -> https://10.8.10.189:11443",
		"homeassistant.mesh.homelabb.cc -> http://10.8.20.2:8123",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("list output missing %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "(mesh_tls)") {
		t.Errorf("list output includes the snippet:\n%s", stdout)
	}
}

func TestShow(t *testing.T) {
	code, stdout, stderr := runCLI(t, "", "service", "show", "notes", "--file", fixturePath())
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	want := "notes.mesh.homelabb.cc {\n\timport mesh_tls\n\treverse_proxy http://127.0.0.1:46549\n}\n"
	if stdout != want {
		t.Errorf("show = %q, want %q", stdout, want)
	}
}

func TestAdd(t *testing.T) {
	path := copyFixture(t)
	code, stdout, stderr := runCLI(t, "", "service", "add", "10.0.0.7:7000", "newone", "--yes", "--file", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	if !strings.Contains(stdout, "Backup: ") || !strings.Contains(stdout, "Validated: skipped") {
		t.Errorf("stdout = %s", stdout)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "newone.mesh.homelabb.cc {\n\timport mesh_tls\n\treverse_proxy http://10.0.0.7:7000\n}\n") {
		t.Errorf("new block missing:\n%s", data)
	}
	backups, err := filepath.Glob(path + ".bak-*")
	if err != nil || len(backups) != 1 {
		t.Errorf("backups = %v, %v", backups, err)
	}
}

func TestAddExistingFails(t *testing.T) {
	path := copyFixture(t)
	before, _ := os.ReadFile(path)
	code, _, stderr := runCLI(t, "", "service", "add", "10.0.0.7", "homeassistant", "--yes", "--file", path)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(stderr, "already exists") {
		t.Errorf("stderr = %s", stderr)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("file changed after a refused add")
	}
}

func TestEditFlagAfterArgument(t *testing.T) {
	path := copyFixture(t)
	code, _, stderr := runCLI(t, "", "service", "edit", "homeassistant", "--upstream", "10.8.20.10:8124", "--yes", "--file", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "reverse_proxy http://10.8.20.10:8124") {
		t.Errorf("dial not edited:\n%s", data)
	}
	if !strings.Contains(string(data), "header_up -X-Forwarded-Host") {
		t.Error("edit removed the rest of the block")
	}
}

func TestDryRunDoesNotWrite(t *testing.T) {
	path := copyFixture(t)
	before, _ := os.ReadFile(path)
	code, stdout, stderr := runCLI(t, "", "service", "edit", "notes", "--upstream", "10.0.0.1", "--dry-run", "--file", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	if !strings.Contains(stdout, "Dry run: no changes applied.") {
		t.Errorf("stdout = %s", stdout)
	}
	if !strings.Contains(stdout, "reverse_proxy http://10.0.0.1") {
		t.Errorf("diff missing from output:\n%s", stdout)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("dry run wrote the file")
	}
	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 0 {
		t.Errorf("dry run made backups: %v", backups)
	}
}

func TestRemoveNeedsConfirmation(t *testing.T) {
	path := copyFixture(t)
	before, _ := os.ReadFile(path)
	code, stdout, stderr := runCLI(t, "n\n", "service", "remove", "notes", "--file", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	if !strings.Contains(stdout, "Aborted.") {
		t.Errorf("stdout = %s", stdout)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("declined remove wrote the file")
	}

	code, _, stderr = runCLI(t, "y\n", "service", "remove", "notes", "--file", path)
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	after, _ = os.ReadFile(path)
	if strings.Contains(string(after), "notes.mesh.homelabb.cc") {
		t.Error("block was not removed")
	}
	if !strings.Contains(string(after), "homeassistant.mesh.homelabb.cc") {
		t.Error("remove deleted other blocks")
	}
}

func TestUsageErrors(t *testing.T) {
	if code, _, _ := runCLI(t, ""); code != 2 {
		t.Errorf("no args exit = %d, want 2", code)
	}
	if code, _, _ := runCLI(t, "", "service", "add", "only-one-arg", "--file", fixturePath()); code != 2 {
		t.Errorf("missing arg exit = %d, want 2", code)
	}
	if code, _, stderr := runCLI(t, "", "service", "list", "--bogus"); code != 2 || !strings.Contains(stderr, "unknown flag") {
		t.Errorf("unknown flag exit = %d, stderr = %s", code, stderr)
	}
	if code, _, _ := runCLI(t, "", "service", "edit", "notes", "--file", fixturePath()); code != 2 {
		t.Errorf("edit without --upstream exit = %d, want 2", code)
	}
	if code, _, _ := runCLI(t, "", "service", "list", "--yes", "--file", fixturePath()); code != 2 {
		t.Errorf("list with --yes exit = %d, want 2", code)
	}
}

func TestMissingLocalFile(t *testing.T) {
	code, _, stderr := runCLI(t, "", "service", "list", "--file", filepath.Join(t.TempDir(), "nope"))
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if !strings.Contains(stderr, "read") {
		t.Errorf("stderr = %s", stderr)
	}
}
