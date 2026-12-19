package mesh

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "hostcfg", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func editNotes(old []byte) ([]byte, error) {
	return Parse(old).EditService("notes", "10.0.0.9:9999")
}

func fixedNow() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

type recordedCall struct {
	stdin []byte
	name  string
	args  []string
}

func (c recordedCall) remote() string {
	if len(c.args) == 0 {
		return ""
	}
	return c.args[len(c.args)-1]
}

type fakeRunner struct {
	calls   []recordedCall
	handler func(call recordedCall) (stdout, stderr []byte, err error)
}

func (r *fakeRunner) Run(_ context.Context, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	call := recordedCall{stdin: append([]byte{}, stdin...), name: name, args: append([]string{}, args...)}
	r.calls = append(r.calls, call)
	if r.handler != nil {
		return r.handler(call)
	}
	return nil, nil, nil
}

func TestSSHStoreRead(t *testing.T) {
	runner := &fakeRunner{handler: func(recordedCall) ([]byte, []byte, error) {
		return []byte("contents"), nil, nil
	}}
	store := &SSHStore{Host: "user@example", Path: "/etc/caddy/50-mesh.caddyfile", Runner: runner}
	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "contents" {
		t.Errorf("data = %q", data)
	}
	call := runner.calls[0]
	if call.name != "ssh" {
		t.Errorf("command = %q", call.name)
	}
	wantArgs := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "user@example", "sudo cat -- '/etc/caddy/50-mesh.caddyfile'"}
	if strings.Join(call.args, " ") != strings.Join(wantArgs, " ") {
		t.Errorf("args = %v, want %v", call.args, wantArgs)
	}
}

func TestSSHStoreWrite(t *testing.T) {
	runner := &fakeRunner{}
	store := &SSHStore{Host: "user@example", Path: "/tmp/it's here.caddyfile", Runner: runner}
	if err := store.Write(context.Background(), []byte("new contents")); err != nil {
		t.Fatal(err)
	}
	call := runner.calls[0]
	if !bytes.Equal(call.stdin, []byte("new contents")) {
		t.Errorf("stdin = %q", call.stdin)
	}
	want := "sudo tee -- '/tmp/it'\\''s here.caddyfile' >/dev/null"
	if call.remote() != want {
		t.Errorf("remote = %q, want %q", call.remote(), want)
	}
}

func TestSSHStoreBackupAvoidsExisting(t *testing.T) {
	runner := &fakeRunner{}
	runner.handler = func(call recordedCall) ([]byte, []byte, error) {
		switch {
		case strings.HasPrefix(call.remote(), "if sudo test -e"):
			if strings.Contains(call.remote(), ".bak-stamp'") {
				return []byte("exists\n"), nil, nil
			}
			return nil, nil, nil
		}
		return nil, nil, nil
	}
	store := &SSHStore{Host: "user@example", Path: "/etc/caddy/50-mesh.caddyfile", Runner: runner}
	backup, err := store.Backup(context.Background(), "stamp")
	if err != nil {
		t.Fatal(err)
	}
	if backup != "/etc/caddy/50-mesh.caddyfile.bak-stamp-1" {
		t.Errorf("backup = %q", backup)
	}
	last := runner.calls[len(runner.calls)-1].remote()
	want := "sudo cp -p -- '/etc/caddy/50-mesh.caddyfile' '/etc/caddy/50-mesh.caddyfile.bak-stamp-1'"
	if last != want {
		t.Errorf("last command = %q, want %q", last, want)
	}
}

func TestSSHStoreValidateAndReload(t *testing.T) {
	runner := &fakeRunner{handler: func(recordedCall) ([]byte, []byte, error) {
		return []byte("ok"), nil, nil
	}}
	store := &SSHStore{Host: "h", Path: "/p", Runner: runner}
	out, err := store.Validate(context.Background())
	if err != nil || out != "ok" {
		t.Errorf("Validate = %q, %v", out, err)
	}
	if got := runner.calls[0].remote(); got != DefaultValidateCommand {
		t.Errorf("validate command = %q", got)
	}
	out, err = store.Reload(context.Background())
	if err != nil || out != "ok" {
		t.Errorf("Reload = %q, %v", out, err)
	}
	if got := runner.calls[1].remote(); got != DefaultReloadCommand {
		t.Errorf("reload command = %q", got)
	}
}

func TestSSHStoreErrorIncludesStderr(t *testing.T) {
	runner := &fakeRunner{handler: func(recordedCall) ([]byte, []byte, error) {
		return nil, []byte("Permission denied"), errors.New("exit status 1")
	}}
	store := &SSHStore{Host: "h", Path: "/p", Runner: runner}
	_, err := store.Read(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("error = %v", err)
	}
}

func TestApplyWithSSHStore(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	var written []byte
	runner := &fakeRunner{}
	runner.handler = func(call recordedCall) ([]byte, []byte, error) {
		switch {
		case strings.HasPrefix(call.remote(), "sudo cat"):
			return fixture, nil, nil
		case strings.HasPrefix(call.remote(), "if sudo test -e"):
			return nil, nil, nil
		case strings.HasPrefix(call.remote(), "sudo tee"):
			written = append([]byte{}, call.stdin...)
			return nil, nil, nil
		default:
			return []byte("ok"), nil, nil
		}
	}
	store := &SSHStore{Host: "user@example", Path: "/etc/caddy/50-mesh.caddyfile", Runner: runner}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Validated || !res.Reloaded {
		t.Errorf("result = %+v", res)
	}
	if !bytes.Contains(written, []byte("reverse_proxy http://10.0.0.9:9999")) {
		t.Errorf("written contents missing the edited dial:\n%s", written)
	}
	wantPrefixes := []string{
		"sudo cat",
		"sudo cat",
		"if sudo test -e",
		"sudo cp -p",
		"sudo tee",
		DefaultValidateCommand,
		DefaultReloadCommand,
	}
	if len(runner.calls) != len(wantPrefixes) {
		t.Fatalf("got %d ssh calls, want %d: %v", len(runner.calls), len(wantPrefixes), runner.calls)
	}
	for i, want := range wantPrefixes {
		got := runner.calls[i].remote()
		if i < 5 {
			if !strings.HasPrefix(got, want) {
				t.Errorf("call %d = %q, want prefix %q", i, got, want)
			}
		} else if got != want {
			t.Errorf("call %d = %q, want %q", i, got, want)
		}
	}
}
