package mesh

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Defaults for the-freezer's Caddy installation.
const (
	DefaultHost            = "core@10.64.0.3"
	DefaultRemotePath      = "/var/home/proxy/appdata/caddy/caddyfile.d/50-mesh.caddyfile"
	DefaultValidateCommand = "sudo podman exec systemd-caddy caddy validate --config /etc/caddy/dev.Caddyfile --adapter caddyfile"
	DefaultReloadCommand   = "sudo podman exec systemd-caddy caddy reload --config /etc/caddy/dev.Caddyfile --adapter caddyfile"
)

// Runner executes a command. It exists so tests can fake SSH.
type Runner interface {
	Run(ctx context.Context, stdin []byte, name string, args ...string) (stdout, stderr []byte, err error)
}

// ExecRunner runs commands with os/exec.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// SSHStore operates on a Caddyfile on a remote host over SSH. File access and
// the Caddy commands run through sudo, which is passwordless on the-freezer.
type SSHStore struct {
	Host            string
	Path            string
	Runner          Runner
	ValidateCommand string
	ReloadCommand   string
}

func (s *SSHStore) Describe() string {
	return s.host() + ":" + s.Path
}

func (s *SSHStore) host() string {
	if s.Host == "" {
		return DefaultHost
	}
	return s.Host
}

func (s *SSHStore) run(ctx context.Context, stdin []byte, remote string) ([]byte, []byte, error) {
	runner := s.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", s.host(), remote}
	return runner.Run(ctx, stdin, "ssh", args...)
}

func remoteError(action string, stderr []byte, err error) error {
	msg := strings.TrimSpace(string(stderr))
	if msg != "" {
		return fmt.Errorf("%s: %w: %s", action, err, msg)
	}
	return fmt.Errorf("%s: %w", action, err)
}

func (s *SSHStore) Read(ctx context.Context) ([]byte, error) {
	out, stderr, err := s.run(ctx, nil, "sudo cat -- "+shellQuote(s.Path))
	if err != nil {
		return nil, remoteError("read "+s.Path, stderr, err)
	}
	return out, nil
}

func (s *SSHStore) Write(ctx context.Context, data []byte) error {
	_, stderr, err := s.run(ctx, data, "sudo tee -- "+shellQuote(s.Path)+" >/dev/null")
	if err != nil {
		return remoteError("write "+s.Path, stderr, err)
	}
	return nil
}

func (s *SSHStore) Backup(ctx context.Context, stamp string) (string, error) {
	base := s.Path + ".bak-" + stamp
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
		out, stderr, err := s.run(ctx, nil, "if sudo test -e "+shellQuote(candidate)+"; then echo exists; fi")
		if err != nil {
			return "", remoteError("check backup path "+candidate, stderr, err)
		}
		if strings.TrimSpace(string(out)) == "exists" {
			continue
		}
		_, stderr, err = s.run(ctx, nil, "sudo cp -p -- "+shellQuote(s.Path)+" "+shellQuote(candidate))
		if err != nil {
			return "", remoteError("create backup "+candidate, stderr, err)
		}
		return candidate, nil
	}
}

func (s *SSHStore) Restore(ctx context.Context, backup string) error {
	_, stderr, err := s.run(ctx, nil, "sudo cp -p -- "+shellQuote(backup)+" "+shellQuote(s.Path))
	if err != nil {
		return remoteError("restore "+s.Path+" from "+backup, stderr, err)
	}
	return nil
}

func (s *SSHStore) Validate(ctx context.Context) (string, error) {
	cmd := s.ValidateCommand
	if cmd == "" {
		cmd = DefaultValidateCommand
	}
	out, stderr, err := s.run(ctx, nil, cmd)
	combined := combineOutput(out, stderr)
	if err != nil {
		return combined, fmt.Errorf("caddy validate: %w", err)
	}
	return combined, nil
}

func (s *SSHStore) Reload(ctx context.Context) (string, error) {
	cmd := s.ReloadCommand
	if cmd == "" {
		cmd = DefaultReloadCommand
	}
	out, stderr, err := s.run(ctx, nil, cmd)
	combined := combineOutput(out, stderr)
	if err != nil {
		return combined, fmt.Errorf("caddy reload: %w", err)
	}
	return combined, nil
}

func combineOutput(stdout, stderr []byte) string {
	out := strings.TrimSpace(string(stdout))
	errOut := strings.TrimSpace(string(stderr))
	switch {
	case out == "":
		return errOut
	case errOut == "":
		return out
	default:
		return out + "\n" + errOut
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
