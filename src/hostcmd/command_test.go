package hostcmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	caddycmd "github.com/caddyserver/caddy/v2/cmd"
	"github.com/spf13/pflag"
)

func fixedNow() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func loadFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "hostcfg", "testdata", "50-mesh.caddyfile"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "60-managed.caddyfile")
	if err := os.WriteFile(path, loadFixture(t), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func newOptions(t *testing.T, file string) (Options, *bytes.Buffer) {
	t.Helper()
	mainConfig := filepath.Join(t.TempDir(), "Caddyfile")
	body := "{\n\tadmin localhost:2019\n}\n\nimport " + file + "\n"
	if err := os.WriteFile(mainConfig, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return Options{
		File:   file,
		Config: mainConfig,
		Yes:    true,
		Now:    fixedNow,
		Out:    &out,
		In:     strings.NewReader(""),
	}, &out
}

type reloadCall struct {
	admin      string
	configFile string
	configJSON []byte
}

type fakeBackend struct {
	validateErr   error
	reloadErr     error
	runningErr    error
	configJSON    []byte
	runningConfig []byte
	onValidate    func(configFile string, body []byte)
	validated     []string
	stagedBodies  [][]byte
	reloads       []reloadCall
}

func (b *fakeBackend) Validate(configFile string, body []byte) ([]byte, error) {
	b.validated = append(b.validated, configFile)
	b.stagedBodies = append(b.stagedBodies, append([]byte{}, body...))
	if b.onValidate != nil {
		b.onValidate(configFile, body)
	}
	if b.validateErr != nil {
		return nil, b.validateErr
	}
	if b.configJSON != nil {
		return b.configJSON, nil
	}
	return []byte(`{}`), nil
}

func (b *fakeBackend) RunningConfig(string) ([]byte, error) {
	if b.runningErr != nil {
		return nil, b.runningErr
	}
	return b.runningConfig, nil
}

func (b *fakeBackend) Reload(admin, configFile string, configJSON []byte) error {
	b.reloads = append(b.reloads, reloadCall{admin: admin, configFile: configFile, configJSON: append([]byte{}, configJSON...)})
	return b.reloadErr
}

func TestAddHostCreatesFragment(t *testing.T) {
	file := filepath.Join(t.TempDir(), "60-managed.caddyfile")
	opts, out := newOptions(t, file)
	opts.Imports = []string{"tls_snippet"}
	backend := &fakeBackend{}
	if err := AddHost(context.Background(), "app.example.com", "10.0.0.1:8080", opts, backend); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "app.example.com {\n\timport tls_snippet\n\treverse_proxy http://10.0.0.1:8080\n}\n"
	if string(data) != want {
		t.Errorf("fragment = %q, want %q", data, want)
	}
	if len(backend.validated) != 1 || backend.validated[0] != opts.Config {
		t.Errorf("validated = %v", backend.validated)
	}
	if len(backend.reloads) != 1 || backend.reloads[0].admin != "localhost:2019" {
		t.Errorf("reloads = %+v", backend.reloads)
	}
	if !strings.Contains(out.String(), "Validated: OK") || !strings.Contains(out.String(), "Reloaded: localhost:2019") {
		t.Errorf("output = %s", out)
	}
}

func TestAddHostUpdatesExistingBlock(t *testing.T) {
	file := writeFixture(t)
	fixture := loadFixture(t)
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{}
	if err := AddHost(context.Background(), "notes.mesh.homelabb.cc", "10.0.0.9:9000", opts, backend); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace(fixture, []byte("http://127.0.0.1:46549"), []byte("http://10.0.0.9:9000"), 1)
	if !bytes.Equal(data, want) {
		t.Errorf("update changed more than the dial:\n--- got ---\n%s\n--- want ---\n%s", data, want)
	}
}

func TestAddHostRefusesAmbiguousDuplicate(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dup.caddyfile")
	dup, err := os.ReadFile(filepath.Join("..", "hostcfg", "testdata", "duplicate.caddyfile"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, dup, 0o644); err != nil {
		t.Fatal(err)
	}
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{}
	err = AddHost(context.Background(), "dup.mesh.homelabb.cc", "10.0.0.1", opts, backend)
	if err == nil || !strings.Contains(err.Error(), "matches 2 blocks") {
		t.Fatalf("error = %v", err)
	}
	if len(backend.validated) != 0 {
		t.Error("ambiguous host was validated or written")
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(after, dup) {
		t.Error("file changed after a refused add")
	}
}

func TestAddHostDryRun(t *testing.T) {
	file := writeFixture(t)
	before, _ := os.ReadFile(file)
	opts, out := newOptions(t, file)
	opts.DryRun = true
	if err := AddHost(context.Background(), "new.example.com", "10.0.0.1", opts, &fakeBackend{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Dry run: no changes applied.") {
		t.Errorf("output = %s", out)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(before, after) {
		t.Error("dry run wrote the fragment")
	}
	backups, _ := filepath.Glob(file + ".bak-*")
	if len(backups) != 0 {
		t.Errorf("dry run made backups: %v", backups)
	}
}

func TestAddHostDeclined(t *testing.T) {
	file := writeFixture(t)
	before, _ := os.ReadFile(file)
	opts, out := newOptions(t, file)
	opts.Yes = false
	opts.In = strings.NewReader("n\n")
	if err := AddHost(context.Background(), "new.example.com", "10.0.0.1", opts, &fakeBackend{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Aborted.") {
		t.Errorf("output = %s", out)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(before, after) {
		t.Error("declined add wrote the fragment")
	}
}

func TestAddHostValidationFailureLeavesFileUntouched(t *testing.T) {
	file := writeFixture(t)
	fixture := loadFixture(t)
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{validateErr: errors.New("bad config")}
	err := AddHost(context.Background(), "new.example.com", "10.0.0.1", opts, backend)
	if err == nil || !strings.Contains(err.Error(), "validating") || !strings.Contains(err.Error(), "bad config") {
		t.Fatalf("error = %v", err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(after, fixture) {
		t.Error("fragment changed after a validation failure")
	}
	backups, _ := filepath.Glob(file + ".bak-*")
	if len(backups) != 0 {
		t.Errorf("backups = %v, want none", backups)
	}
	if len(backend.reloads) != 0 {
		t.Error("reload ran after a failed validation")
	}
}

func TestAddHostReloadFailureKeepsChange(t *testing.T) {
	file := writeFixture(t)
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{reloadErr: errors.New("caddy is down")}
	err := AddHost(context.Background(), "new.example.com", "10.0.0.1", opts, backend)
	if err == nil || !strings.Contains(err.Error(), "reloading via") || !strings.Contains(err.Error(), "caddy is down") {
		t.Fatalf("error = %v", err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Contains(after, []byte("new.example.com")) {
		t.Error("reload failure reverted a valid fragment")
	}
}

func TestAddHostAdminOverride(t *testing.T) {
	file := writeFixture(t)
	opts, _ := newOptions(t, file)
	opts.Admin = "localhost:2020"
	backend := &fakeBackend{}
	if err := AddHost(context.Background(), "new.example.com", "10.0.0.1", opts, backend); err != nil {
		t.Fatal(err)
	}
	if len(backend.reloads) != 1 || backend.reloads[0].admin != "localhost:2020" {
		t.Errorf("reloads = %+v", backend.reloads)
	}
}

func TestRemoveHost(t *testing.T) {
	file := writeFixture(t)
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{}
	if err := RemoveHost(context.Background(), "notes.mesh.homelabb.cc", opts, backend); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(file)
	if bytes.Contains(after, []byte("notes.mesh.homelabb.cc")) {
		t.Error("block was not removed")
	}
	if !bytes.Contains(after, []byte("homeassistant.mesh.homelabb.cc")) {
		t.Error("remove deleted other blocks")
	}
	if len(backend.reloads) != 1 {
		t.Errorf("reloads = %+v", backend.reloads)
	}
}

func TestRemoveHostMissing(t *testing.T) {
	file := writeFixture(t)
	before, _ := os.ReadFile(file)
	opts, _ := newOptions(t, file)
	err := RemoveHost(context.Background(), "missing.example.com", opts, &fakeBackend{})
	if err == nil || !strings.Contains(err.Error(), "no block matches") {
		t.Fatalf("error = %v", err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(before, after) {
		t.Error("file changed after a failed remove")
	}
}

func TestAddHostValidatesCandidateBeforeWriting(t *testing.T) {
	file := writeFixture(t)
	fixture := loadFixture(t)
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{}
	var candidatePath string
	var candidateData []byte
	backend.onValidate = func(_ string, body []byte) {
		live, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(live, fixture) {
			t.Errorf("live fragment changed before validation: %v", err)
		}
		candidatePath = stagedImportPath(t, body)
		if candidatePath == file {
			t.Errorf("staged config still imports the live fragment")
		}
		candidateData, err = os.ReadFile(candidatePath)
		if err != nil {
			t.Errorf("read candidate: %v", err)
		}
	}
	if err := AddHost(context.Background(), "new.example.com", "10.0.0.1", opts, backend); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(candidateData, []byte("new.example.com")) {
		t.Errorf("candidate = %s", candidateData)
	}
	if _, err := os.Stat(candidatePath); !os.IsNotExist(err) {
		t.Errorf("candidate %s was not cleaned up: %v", candidatePath, err)
	}
}

func stagedImportPath(t *testing.T, body []byte) string {
	t.Helper()
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && fields[0] == "import" {
			return fields[1]
		}
	}
	t.Fatalf("no import in staged config:\n%s", body)
	return ""
}

func TestAddHostSkipsUnchangedReload(t *testing.T) {
	file := writeFixture(t)
	opts, out := newOptions(t, file)
	payload := []byte(`{"apps":{}}`)
	backend := &fakeBackend{configJSON: payload, runningConfig: payload}
	if err := AddHost(context.Background(), "notes.mesh.homelabb.cc", "10.0.0.9:9000", opts, backend); err != nil {
		t.Fatal(err)
	}
	if len(backend.reloads) != 0 {
		t.Errorf("reloads = %+v, want none", backend.reloads)
	}
	if !strings.Contains(out.String(), "reload skipped") {
		t.Errorf("output = %s", out)
	}
}

func TestAddHostReloadsChangedConfig(t *testing.T) {
	file := writeFixture(t)
	opts, _ := newOptions(t, file)
	backend := &fakeBackend{
		configJSON:    []byte(`{"apps":{"http":{}}}`),
		runningConfig: []byte(`{"apps":{}}`),
	}
	if err := AddHost(context.Background(), "notes.mesh.homelabb.cc", "10.0.0.9:9000", opts, backend); err != nil {
		t.Fatal(err)
	}
	if len(backend.reloads) != 1 {
		t.Errorf("reloads = %+v, want one", backend.reloads)
	}
}

func TestNormalizeImports(t *testing.T) {
	tests := []struct {
		in      []string
		want    []string
		wantErr bool
	}{
		{in: nil, want: []string{}},
		{in: []string{"mesh_tls"}, want: []string{"import mesh_tls"}},
		{in: []string{"import mesh_tls"}, want: []string{"import mesh_tls"}},
		{in: []string{"", " x "}, want: []string{"import x"}},
		{in: []string{"a\nb"}, wantErr: true},
	}
	for _, tt := range tests {
		got, err := normalizeImports(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("normalizeImports(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeImports(%q): %v", tt.in, err)
			continue
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("normalizeImports(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRegister(t *testing.T) {
	Register()
	Register() // must be idempotent
	commands := caddycmd.Commands()
	for _, name := range []string{"add-host", "remove-host"} {
		if _, ok := commands[name]; !ok {
			t.Errorf("command %q is not registered", name)
		}
	}
}

func TestRunAddHostFlags(t *testing.T) {
	file := writeFixture(t)
	fs := pflag.NewFlagSet("add-host", pflag.ContinueOnError)
	fs.String("file", "", "")
	fs.String("config", "", "")
	fs.String("admin", "", "")
	fs.Bool("yes", false, "")
	fs.Bool("dry-run", false, "")
	fs.StringArray("import", nil, "")
	if err := fs.Parse([]string{
		"--file", file,
		"--config", "/tmp/main.Caddyfile",
		"--dry-run",
		"--import", "mesh_tls",
		"10.0.0.1", "new.example.com",
	}); err != nil {
		t.Fatal(err)
	}
	code, err := runAddHost(caddycmd.Flags{FlagSet: fs})
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
}

func TestRunRemoveHostFlags(t *testing.T) {
	file := writeFixture(t)
	fs := pflag.NewFlagSet("remove-host", pflag.ContinueOnError)
	fs.String("file", "", "")
	fs.String("config", "", "")
	fs.String("admin", "", "")
	fs.Bool("yes", false, "")
	fs.Bool("dry-run", false, "")
	if err := fs.Parse([]string{
		"--file", file,
		"--config", "/tmp/main.Caddyfile",
		"--dry-run",
		"notes.mesh.homelabb.cc",
	}); err != nil {
		t.Fatal(err)
	}
	code, err := runRemoveHost(caddycmd.Flags{FlagSet: fs})
	if err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
}
