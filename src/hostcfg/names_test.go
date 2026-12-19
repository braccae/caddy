package hostcfg

import "testing"

func TestNormalizeHost(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "app.example.com", want: "app.example.com"},
		{in: "https://App.Example.com/", want: "app.example.com"},
		{in: "app.example.com:443", want: "app.example.com"},
		{in: "single", want: "single"},
		{in: " app.example.com ", want: "app.example.com"},
		{in: "", wantErr: true},
		{in: "bad_name", wantErr: true},
		{in: "-bad", wantErr: true},
		{in: "bad-", wantErr: true},
		{in: "a..b", wantErr: true},
	}
	for _, tt := range tests {
		got, err := NormalizeHost(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("NormalizeHost(%q) = %q, want error", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeHost(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", tt.in, got, tt.want)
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
		{in: "host:", wantErr: true},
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
