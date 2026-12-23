package config

import (
	"io"
	"strings"
	"testing"
)

func TestParse_home(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		env  map[string]string
		want string // part of the error, or "" for none
	}{
		{"all set", map[string]string{"BIELD_HOME_LISTEN": "192.168.1.10:443", "BIELD_HOME_NAME": "a.example.com", "BIELD_CLOUDFLARE_TOKEN": "t"}, ""},
		{"off", nil, ""},
		{"only a name", map[string]string{"BIELD_HOME_NAME": "a.example.com"}, "BIELD_HOME_LISTEN"},
		{"no port", map[string]string{"BIELD_HOME_LISTEN": "192.168.1.10", "BIELD_HOME_NAME": "a.example.com", "BIELD_CLOUDFLARE_TOKEN": "t"}, "address and port"},
		{"no name", map[string]string{"BIELD_HOME_LISTEN": ":443", "BIELD_CLOUDFLARE_TOKEN": "t"}, "isn't a full name"},
		{"no token", map[string]string{"BIELD_HOME_LISTEN": ":443", "BIELD_HOME_NAME": "a.example.com"}, "needs a Cloudflare token"},
		{"two tokens", map[string]string{"BIELD_HOME_LISTEN": ":443", "BIELD_HOME_NAME": "a.example.com", "BIELD_CLOUDFLARE_TOKEN": "t", "BIELD_CLOUDFLARE_TOKEN_FILE": "/f"}, "not both"},
		{"a demo", map[string]string{"BIELD_HOME_LISTEN": ":443", "BIELD_HOME_NAME": "a.example.com", "BIELD_CLOUDFLARE_TOKEN": "t", "BIELD_DEMO": "true"}, "demo"},
	} {
		_, err := Parse([]string{"--data-dir", "/data"}, func(k string) string { return tt.env[k] }, io.Discard)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: Parse() error = %v, want %q", tt.name, err, tt.want)
		}
	}
}
