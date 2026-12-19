package hostcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func importPaths(body []byte) []string {
	var paths []string
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && fields[0] == "import" {
			paths = append(paths, fields[1])
		}
	}
	return paths
}

func TestStageConfigExpandsGlob(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "60-managed.caddyfile")
	other := filepath.Join(dir, "10-other.caddyfile")
	if err := os.WriteFile(live, []byte("# live\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("# other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainConfig := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(mainConfig, []byte("import "+filepath.Join(dir, "*.caddyfile")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	candidate := []byte("candidate.example.com {\n\treverse_proxy http://127.0.0.1:2\n}\n")
	body, cleanup, err := stageConfig(mainConfig, live, candidate)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	imports := importPaths(body)
	if len(imports) != 2 {
		t.Fatalf("imports = %v, want two", imports)
	}
	if imports[0] != other {
		t.Errorf("imports[0] = %q, want %q", imports[0], other)
	}
	if imports[1] == live {
		t.Errorf("staged config still imports the live fragment")
	}
	data, err := os.ReadFile(imports[1])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(candidate) {
		t.Errorf("candidate = %q, want %q", data, candidate)
	}
}

func TestStageConfigMissingFragment(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "10-other.caddyfile")
	if err := os.WriteFile(other, []byte("# other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(dir, "60-managed.caddyfile") // does not exist yet
	mainConfig := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(mainConfig, []byte("import "+filepath.Join(dir, "*.caddyfile")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, cleanup, err := stageConfig(mainConfig, live, []byte("candidate.example.com {\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	imports := importPaths(body)
	if len(imports) != 2 || imports[0] != other {
		t.Errorf("imports = %v", imports)
	}
	if imports[1] == live {
		t.Error("staged config imports the missing live fragment")
	}
}

func TestStageConfigExactImportKeepsArgs(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "60-managed.caddyfile")
	if err := os.WriteFile(live, []byte("# live\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainConfig := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(mainConfig, []byte("import "+live+" arg1 arg2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, cleanup, err := stageConfig(mainConfig, live, []byte("candidate.example.com {\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	line := strings.TrimSpace(string(body))
	if !strings.HasPrefix(line, "import ") || !strings.HasSuffix(line, " arg1 arg2") {
		t.Errorf("staged line = %q", line)
	}
	if strings.Contains(line, live) {
		t.Errorf("staged line imports the live fragment: %q", line)
	}
}

func TestStageConfigNoImport(t *testing.T) {
	dir := t.TempDir()
	mainConfig := filepath.Join(dir, "Caddyfile")
	if err := os.WriteFile(mainConfig, []byte("example.com {\n\trespond ok\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := stageConfig(mainConfig, filepath.Join(dir, "60-managed.caddyfile"), []byte("x.example.com {\n}\n"))
	if err == nil || !strings.Contains(err.Error(), "does not import") {
		t.Errorf("error = %v", err)
	}
}
