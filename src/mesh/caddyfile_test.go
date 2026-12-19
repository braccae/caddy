package mesh

import (
	"bytes"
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

func TestServices(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	got := f.Services()
	want := []Service{
		{Hostname: "notes.mesh.homelabb.cc", Upstream: "http://127.0.0.1:46549"},
		{Hostname: "unifi.mesh.homelabb.cc", Upstream: "https://10.8.10.189:11443"},
		{Hostname: "homeassistant.mesh.homelabb.cc", Upstream: "http://10.8.20.2:8123"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d services, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("service %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestBlockMatching(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	for _, name := range []string{"homeassistant", "homeassistant.mesh.homelabb.cc", "HomeAssistant", "https://homeassistant.mesh.homelabb.cc/"} {
		b, err := f.Block(name)
		if err != nil {
			t.Errorf("Block(%q): %v", name, err)
			continue
		}
		if b.Upstream != "http://10.8.20.2:8123" {
			t.Errorf("Block(%q) upstream = %q", name, b.Upstream)
		}
	}
	if _, err := f.Block("missing"); err == nil || !strings.Contains(err.Error(), "no service matches") {
		t.Errorf("Block(missing) error = %v", err)
	}

	dup := Parse(loadFixture(t, "duplicate.caddyfile"))
	if _, err := dup.Block("dup"); err == nil || !strings.Contains(err.Error(), "matches 2 blocks") {
		t.Errorf("Block(dup) error = %v", err)
	}
}

func TestAddService(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	out, err := f.AddService("newservice", "10.0.0.5:8080")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(out, []byte("newservice.mesh.homelabb.cc {\n\timport mesh_tls\n\treverse_proxy http://10.0.0.5:8080\n}\n")) {
		t.Errorf("unexpected appended block:\n%s", out)
	}
	if !bytes.Contains(out, []byte("\n\nnewservice.mesh.homelabb.cc {")) {
		t.Errorf("new block is not separated by a blank line:\n%s", out)
	}
	parsed := Parse(out)
	if len(parsed.Blocks) != 4 {
		t.Fatalf("got %d blocks after add, want 4", len(parsed.Blocks))
	}
	if b, err := parsed.Block("newservice"); err != nil || b.Upstream != "http://10.0.0.5:8080" {
		t.Errorf("new block = %+v, %v", b, err)
	}

	if _, err := f.AddService("homeassistant", "10.0.0.6"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("adding an existing service error = %v", err)
	}
	if _, err := f.AddService("bad_name", "10.0.0.6"); err == nil {
		t.Error("adding an invalid name did not fail")
	}
	if _, err := f.AddService("ok", "ftp://nope"); err == nil {
		t.Error("adding an invalid upstream did not fail")
	}
}

func TestAddKeepsFullHostnameAndScheme(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	out, err := f.AddService("full.mesh.homelabb.cc", "https://10.9.9.9:8443")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("full.mesh.homelabb.cc {\n\timport mesh_tls\n\treverse_proxy https://10.9.9.9:8443\n}\n")) {
		t.Errorf("unexpected appended block:\n%s", out)
	}
}

func TestEditServiceOnlyChangesDial(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	f := Parse(fixture)
	out, err := f.EditService("homeassistant", "10.8.20.9:9000")
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Replace(fixture, []byte("http://10.8.20.2:8123"), []byte("http://10.8.20.9:9000"), 1)
	if !bytes.Equal(out, want) {
		t.Errorf("edit changed more than the dial:\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
}

func TestEditServiceErrors(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	if _, err := f.EditService("missing", "10.0.0.1"); err == nil || !strings.Contains(err.Error(), "no service matches") {
		t.Errorf("edit missing error = %v", err)
	}
	dup := Parse(loadFixture(t, "duplicate.caddyfile"))
	if _, err := dup.EditService("dup", "10.0.0.1"); err == nil || !strings.Contains(err.Error(), "matches 2 blocks") {
		t.Errorf("edit duplicate error = %v", err)
	}
	odd := Parse(loadFixture(t, "odd.caddyfile"))
	if _, err := odd.EditService("health", "10.0.0.1"); err == nil || !strings.Contains(err.Error(), "no reverse_proxy") {
		t.Errorf("edit block without reverse_proxy error = %v", err)
	}
}

func TestOneLineBlock(t *testing.T) {
	f := Parse(loadFixture(t, "odd.caddyfile"))
	b, err := f.Block("one")
	if err != nil {
		t.Fatal(err)
	}
	if b.Upstream != "http://10.0.0.3:9000" {
		t.Errorf("upstream = %q", b.Upstream)
	}
	out, err := f.EditService("one", "https://10.0.0.4:9443")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("one.mesh.homelabb.cc { reverse_proxy https://10.0.0.4:9443 }")) {
		t.Errorf("one-line block was not edited in place:\n%s", out)
	}
}

func TestRemoveServiceOnlyRemovesBlock(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	f := Parse(fixture)
	b, err := f.Block("unifi")
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]byte{}, fixture[:b.Start]...), fixture[b.End:]...)
	out, err := f.RemoveService("unifi")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Errorf("remove changed bytes outside the block:\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
	if bytes.Contains(out, []byte("unifi.mesh.homelabb.cc")) {
		t.Error("removed block is still present")
	}
	if _, err := f.RemoveService("missing"); err == nil {
		t.Error("removing a missing service did not fail")
	}
}

func TestShowService(t *testing.T) {
	f := Parse(loadFixture(t, "50-mesh.caddyfile"))
	raw, err := f.ShowService("notes")
	if err != nil {
		t.Fatal(err)
	}
	want := "notes.mesh.homelabb.cc {\n\timport mesh_tls\n\treverse_proxy http://127.0.0.1:46549\n}\n"
	if string(raw) != want {
		t.Errorf("ShowService = %q, want %q", raw, want)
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
