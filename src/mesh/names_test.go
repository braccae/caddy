package mesh

import "testing"

func TestNormalizeName(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "homeassistant", want: "homeassistant.mesh.homelabb.cc"},
		{in: "homeassistant.mesh.homelabb.cc", want: "homeassistant.mesh.homelabb.cc"},
		{in: "https://HomeAssistant.mesh.homelabb.cc/", want: "homeassistant.mesh.homelabb.cc"},
		{in: "foo.bar", want: "foo.bar.mesh.homelabb.cc"},
		{in: "mesh.homelabb.cc", want: "mesh.homelabb.cc"},
		{in: " HomeAssistant ", want: "homeassistant.mesh.homelabb.cc"},
		{in: "", wantErr: true},
		{in: "bad_name", wantErr: true},
		{in: "-bad", wantErr: true},
		{in: "bad-", wantErr: true},
		{in: "a..b", wantErr: true},
	}
	for _, tt := range tests {
		got, err := NormalizeName(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("NormalizeName(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeName(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("NormalizeName(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNormalizeUpstream(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "10.0.0.1:8080", want: "http://10.0.0.1:8080"},
		{in: "host", want: "http://host"},
		{in: "host:80", want: "http://host:80"},
		{in: "http://host:80", want: "http://host:80"},
		{in: "https://host:443", want: "https://host:443"},
		{in: "http://host:80/path", want: "http://host:80/path"},
		{in: "[::1]:8080", want: "http://[::1]:8080"},
		{in: "", wantErr: true},
		{in: "ftp://host", wantErr: true},
		{in: "http://", wantErr: true},
		{in: "host/path", wantErr: true},
	}
	for _, tt := range tests {
		got, err := NormalizeUpstream(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("NormalizeUpstream(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeUpstream(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("NormalizeUpstream(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
