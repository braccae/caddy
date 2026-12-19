package hostcmd

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/caddyserver/caddy/v2"
	caddycmd "github.com/caddyserver/caddy/v2/cmd"
)

// DefaultConfigPath mirrors the container's "caddy run --config
// /etc/caddy/$MODE.Caddyfile" default. CADDY_CONFIG overrides it.
func DefaultConfigPath() string {
	if p := os.Getenv("CADDY_CONFIG"); p != "" {
		return p
	}
	mode := os.Getenv("MODE")
	if mode == "" {
		mode = "dev"
	}
	return filepath.Join("/etc/caddy", mode+".Caddyfile")
}

// Backend adapts and validates the full Caddy config and reloads a running
// instance. It is an interface so command tests do not need a real Caddy.
type Backend interface {
	// Validate adapts configFile with the caddyfile adapter, validates the
	// result in-process and returns the adapted JSON.
	Validate(configFile string) ([]byte, error)
	// Reload posts the adapted JSON to the admin API.
	Reload(adminAddr, configFile string, configJSON []byte) error
}

// DefaultBackend uses the Caddy instance this command is compiled into.
type DefaultBackend struct{}

func (DefaultBackend) Validate(configFile string) ([]byte, error) {
	if configFile == "" {
		return nil, fmt.Errorf("no main config file (use --config)")
	}
	config, _, _, err := caddycmd.LoadConfig(configFile, "caddyfile")
	if err != nil {
		return nil, err
	}
	if len(config) == 0 {
		return nil, fmt.Errorf("no config loaded from %s", configFile)
	}
	// Validate the cleaned config but keep the original (with @id metadata)
	// for the admin API reload.
	clean := caddy.RemoveMetaFields(config)
	var cfg *caddy.Config
	if err := caddy.StrictUnmarshalJSON(clean, &cfg); err != nil {
		return nil, fmt.Errorf("decoding adapted config: %w", err)
	}
	if err := caddy.Validate(cfg); err != nil {
		return nil, err
	}
	return config, nil
}

func (DefaultBackend) Reload(adminAddr, configFile string, configJSON []byte) error {
	headers := make(http.Header)
	headers.Set("Caddy-Config-Source-File", configFile)
	headers.Set("Caddy-Config-Source-Adapter", "caddyfile")
	resp, err := caddycmd.AdminAPIRequest(adminAddr, http.MethodPost, "/load", headers, bytes.NewReader(configJSON))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}
