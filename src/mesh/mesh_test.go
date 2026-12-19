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
