package hostcfg

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseSkipsNonSiteBlocks(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	if len(f.Blocks) != 3 {
		t.Fatalf("got %d blocks, want 3", len(f.Blocks))
	}
	wantNames := []string{
		"notes.mesh.homelabb.cc",
		"unifi.mesh.homelabb.cc",
		"homeassistant.mesh.homelabb.cc",
	}
	wantUpstreams := []string{
		"http://127.0.0.1:46549",
		"https://10.8.10.189:11443",
		"http://10.8.20.2:8123",
	}
	for i, b := range f.Blocks {
		if len(b.Names) != 1 || b.Names[0] != wantNames[i] {
			t.Errorf("block %d names = %v, want [%s]", i, b.Names, wantNames[i])
		}
		if b.Upstream != wantUpstreams[i] {
			t.Errorf("block %d upstream = %q, want %q", i, b.Upstream, wantUpstreams[i])
		}
		// Nested braces must not end the block early.
		if !bytes.HasSuffix(b.Raw, []byte("}\n")) {
			t.Errorf("block %d does not end with a closing brace: %q", i, b.Raw)
		}
	}
}

func TestHosts(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	got := f.Hosts()
	want := []Entry{
		{Hostname: "notes.mesh.homelabb.cc", Upstream: "http://127.0.0.1:46549"},
		{Hostname: "unifi.mesh.homelabb.cc", Upstream: "https://10.8.10.189:11443"},
		{Hostname: "homeassistant.mesh.homelabb.cc", Upstream: "http://10.8.20.2:8123"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestHostMatching(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	for _, name := range []string{
		"homeassistant.mesh.homelabb.cc",
		"HomeAssistant.Mesh.Homelabb.CC",
		"https://homeassistant.mesh.homelabb.cc/",
		"homeassistant.mesh.homelabb.cc:443",
	} {
		b, err := f.Host(name)
		if err != nil {
			t.Errorf("Host(%q): %v", name, err)
			continue
		}
		if b.Upstream != "http://10.8.20.2:8123" {
			t.Errorf("Host(%q) upstream = %q", name, b.Upstream)
		}
	}
	if _, err := f.Host("missing.example.com"); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "no block matches") {
		t.Errorf("Host(missing) error = %v", err)
	}

	dup := Parse(loadFixture(t, "duplicate.caddyfile"))
	if _, err := dup.Host("dup.mesh.homelabb.cc"); !errors.Is(err, ErrAmbiguous) || !strings.Contains(err.Error(), "matches 2 blocks") {
		t.Errorf("Host(dup) error = %v", err)
	}
}

func TestAddHost(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	out, err := f.AddHost("new.example.com", "10.0.0.5:8080", []string{"import tls_snippet"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(out, []byte("new.example.com {\n\timport tls_snippet\n\treverse_proxy http://10.0.0.5:8080\n}\n")) {
		t.Errorf("unexpected appended block:\n%s", out)
	}
	if !bytes.Contains(out, []byte("\n\nnew.example.com {")) {
		t.Errorf("new block is not separated by a blank line:\n%s", out)
	}
	parsed := Parse(out)
	if len(parsed.Blocks) != 4 {
		t.Fatalf("got %d blocks after add, want 4", len(parsed.Blocks))
	}
	if b, err := parsed.Host("new.example.com"); err != nil || b.Upstream != "http://10.0.0.5:8080" {
		t.Errorf("new block = %+v, %v", b, err)
	}

	if _, err := f.AddHost("homeassistant.mesh.homelabb.cc", "10.0.0.6", nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("adding an existing host error = %v", err)
	}
	if _, err := f.AddHost("bad_name", "10.0.0.6", nil); err == nil {
		t.Error("adding an invalid hostname did not fail")
	}
	if _, err := f.AddHost("ok.example.com", "ftp://nope", nil); err == nil {
		t.Error("adding an invalid upstream did not fail")
	}
}

func TestAddHostWithoutImports(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	out, err := f.AddHost("plain.example.com", "https://10.9.9.9:8443", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("plain.example.com {\n\treverse_proxy https://10.9.9.9:8443\n}\n")) {
		t.Errorf("unexpected appended block:\n%s", out)
	}
}

func TestUpsertHost(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	fixture := loadFixture(t, "50-mesh.caddyfile")

	updated, err := f.UpsertHost("notes.mesh.homelabb.cc", "10.0.0.9:9000", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace(fixture, []byte("http://127.0.0.1:46549"), []byte("http://10.0.0.9:9000"), 1)
	if !bytes.Equal(updated, want) {
		t.Errorf("upsert changed more than the dial:\n--- got ---\n%s\n--- want ---\n%s", updated, want)
	}

	added, err := f.UpsertHost("brand-new.example.com", "10.0.0.1", []string{"import x"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(added, []byte("brand-new.example.com {\n\timport x\n\treverse_proxy http://10.0.0.1\n}\n")) {
		t.Errorf("upsert did not append the block:\n%s", added)
	}

	dup := Parse(loadFixture(t, "duplicate.caddyfile"))
	if _, err := dup.UpsertHost("dup.mesh.homelabb.cc", "10.0.0.1", nil); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("upsert duplicate error = %v", err)
	}
}

func TestEditHostOnlyChangesDial(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	f := Parse(fixture)
	out, err := f.EditHost("homeassistant.mesh.homelabb.cc", "10.8.20.9:9000")
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace(fixture, []byte("http://10.8.20.2:8123"), []byte("http://10.8.20.9:9000"), 1)
	if !bytes.Equal(out, want) {
		t.Errorf("edit changed more than the dial:\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
}

func TestEditHostErrors(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	if _, err := f.EditHost("missing.example.com", "10.0.0.1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("edit missing error = %v", err)
	}
	dup := Parse(loadFixture(t, "duplicate.caddyfile"))
	if _, err := dup.EditHost("dup.mesh.homelabb.cc", "10.0.0.1"); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("edit duplicate error = %v", err)
	}
	odd := Parse(loadFixture(t, "odd.caddyfile"))
	if _, err := odd.EditHost("health.mesh.homelabb.cc", "10.0.0.1"); err == nil || !strings.Contains(err.Error(), "no reverse_proxy") {
		t.Errorf("edit block without reverse_proxy error = %v", err)
	}
}

func TestOneLineBlock(t *testing.T) {
	f := Parse(loadFixture(t, "odd.caddyfile"))
	b, err := f.Host("one.mesh.homelabb.cc")
	if err != nil {
		t.Fatal(err)
	}
	if b.Upstream != "http://10.0.0.3:9000" {
		t.Errorf("upstream = %q", b.Upstream)
	}
	out, err := f.EditHost("one.mesh.homelabb.cc", "https://10.0.0.4:9443")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("one.mesh.homelabb.cc { reverse_proxy https://10.0.0.4:9443 }")) {
		t.Errorf("one-line block was not edited in place:\n%s", out)
	}
}

func TestRemoveHostOnlyRemovesBlock(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	f := Parse(fixture)
	b, err := f.Host("unifi.mesh.homelabb.cc")
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte{}, fixture[:b.Start]...), fixture[b.End:]...)
	out, err := f.RemoveHost("unifi.mesh.homelabb.cc")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Errorf("remove changed bytes outside the block:\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
	if bytes.Contains(out, []byte("unifi.mesh.homelabb.cc")) {
		t.Error("removed block is still present")
	}
	if _, err := f.RemoveHost("missing.example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing a missing host error = %v", err)
	}
}

func TestShowHost(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	raw, err := f.ShowHost("notes.mesh.homelabb.cc")
	if err != nil {
		t.Fatal(err)
	}
	want := "notes.mesh.homelabb.cc {\n\timport mesh_tls\n\treverse_proxy http://127.0.0.1:46549\n}\n"
	if string(raw) != want {
		t.Errorf("ShowHost = %q, want %q", raw, want)
	}
}

func TestExistingImports(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	got := f.ExistingImports()
	if len(got) != 1 || got[0] != "import mesh_tls" {
		t.Errorf("ExistingImports = %v", got)
	}
}

func TestParseHeaderBraceOnNextLine(t *testing.T) {
	data := []byte("next.mesh.homelabb.cc\n{\n\timport mesh_tls\n\treverse_proxy http://10.1.1.1:80\n}\n")
	f := Parse(data)
	if len(f.Blocks) != 1 {
		t.Fatalf("got %d blocks, want 1", len(f.Blocks))
	}
	if f.Blocks[0].Upstream != "http://10.1.1.1:80" {
		t.Errorf("upstream = %q", f.Blocks[0].Upstream)
	}
}

func TestParseSkipsSnippetWithBraceOnNextLine(t *testing.T) {
	data := []byte("(snip)\n{\n\theader X-Foo bar\n}\n\nsite.mesh.homelabb.cc {\n\timport snip\n\treverse_proxy http://10.0.0.1:80\n}\n")
	f := Parse(data)
	if len(f.Blocks) != 1 {
		t.Fatalf("got %d blocks, want 1", len(f.Blocks))
	}
	if f.Blocks[0].Names[0] != "site.mesh.homelabb.cc" {
		t.Errorf("names = %v", f.Blocks[0].Names)
	}
}

func TestUnifiedDiff(t *testing.T) {
	old := []byte("a\nb\nc\nd\ne\n")
	new := []byte("a\nb\nC\nd\ne\n")
	diff := UnifiedDiff("old", "new", old, new)
	if !strings.Contains(diff, "-c") || !strings.Contains(diff, "+C") {
		t.Errorf("diff missing change:\n%s", diff)
	}
	if UnifiedDiff("same", "same", old, old) != "" {
		t.Error("diff of identical files is not empty")
	}
}
