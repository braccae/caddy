// Command mesh manages mesh.homelabb.cc reverse-proxy entries in the Caddy
// configuration on the-freezer.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"caddy/mesh"
)

type cliConfig struct {
	host     string
	file     string
	yes      bool
	dryRun   bool
	upstream string
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	pos, flags, err := extractFlags(args, map[string]bool{
		"--host":     true,
		"--file":     true,
		"--yes":      false,
		"--dry-run":  false,
		"--upstream": true,
	})
	if err != nil {
		fmt.Fprintf(stderr, "mesh: %v\n", err)
		usage(stderr)
		return 2
	}
	if len(pos) < 2 || pos[0] != "service" {
		usage(stderr)
		return 2
	}
	sub := pos[1]
	rest := pos[2:]

	cfg := cliConfig{host: mesh.DefaultHost}
	if v := os.Getenv("MESH_HOST"); v != "" {
		cfg.host = v
	}
	if v, ok := flags["--host"]; ok {
		cfg.host = v
	}
	if v, ok := flags["--file"]; ok {
		cfg.file = v
	}
	if v, ok := flags["--upstream"]; ok {
		cfg.upstream = v
	}
	cfg.yes = flags["--yes"] == "true"
	cfg.dryRun = flags["--dry-run"] == "true"

	ctx := context.Background()
	store := cfg.store()

	usageErr := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "mesh: "+format+"\n", a...)
		usage(stderr)
		return 2
	}

	switch sub {
	case "add":
		if err := rejectFlags(flags, "--upstream"); err != nil {
			return usageErr("%v", err)
		}
		if len(rest) != 2 {
			return usageErr("service add needs <upstream> <name>")
		}
		upstream, name := rest[0], rest[1]
		err := mutate(ctx, store, cfg, stdin, stdout, func(old []byte) ([]byte, error) {
			return mesh.Parse(old).AddService(name, upstream)
		})
		return report(err, stderr)
	case "list":
		if err := rejectFlags(flags, "--upstream", "--yes", "--dry-run"); err != nil {
			return usageErr("%v", err)
		}
		if len(rest) != 0 {
			return usageErr("service list takes no arguments")
		}
		return report(list(ctx, store, stdout), stderr)
	case "show":
		if err := rejectFlags(flags, "--upstream", "--yes", "--dry-run"); err != nil {
			return usageErr("%v", err)
		}
		if len(rest) != 1 {
			return usageErr("service show needs <name>")
		}
		return report(show(ctx, store, rest[0], stdout), stderr)
	case "edit":
		if len(rest) != 1 {
			return usageErr("service edit needs <name> --upstream <upstream>")
		}
		if cfg.upstream == "" {
			return usageErr("service edit needs --upstream <upstream>")
		}
		name, upstream := rest[0], cfg.upstream
		err := mutate(ctx, store, cfg, stdin, stdout, func(old []byte) ([]byte, error) {
			return mesh.Parse(old).EditService(name, upstream)
		})
		return report(err, stderr)
	case "remove":
		if err := rejectFlags(flags, "--upstream"); err != nil {
			return usageErr("%v", err)
		}
		if len(rest) != 1 {
			return usageErr("service remove needs <name>")
		}
		name := rest[0]
		err := mutate(ctx, store, cfg, stdin, stdout, func(old []byte) ([]byte, error) {
			return mesh.Parse(old).RemoveService(name)
		})
		return report(err, stderr)
	default:
		return usageErr("unknown service command %q", sub)
	}
}

func (c cliConfig) store() mesh.Store {
	if c.file != "" {
		return &mesh.LocalStore{Path: c.file}
	}
	return &mesh.SSHStore{Host: c.host, Path: mesh.DefaultRemotePath}
}

func rejectFlags(flags map[string]string, names ...string) error {
	for _, name := range names {
		if _, ok := flags[name]; ok {
			return fmt.Errorf("%s is not valid for this command", name)
		}
	}
	return nil
}

func report(err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	fmt.Fprintf(stderr, "mesh: %v\n", err)
	return 1
}

func list(ctx context.Context, store mesh.Store, stdout io.Writer) error {
	data, err := store.Read(ctx)
	if err != nil {
		return err
	}
	for _, svc := range mesh.Parse(data).Services() {
		upstream := svc.Upstream
		if upstream == "" {
			upstream = "(none)"
		}
		fmt.Fprintf(stdout, "%s -> %s\n", svc.Hostname, upstream)
	}
	return nil
}

func show(ctx context.Context, store mesh.Store, name string, stdout io.Writer) error {
	data, err := store.Read(ctx)
	if err != nil {
		return err
	}
	raw, err := mesh.Parse(data).ShowService(name)
	if err != nil {
		return err
	}
	if _, err := stdout.Write(raw); err != nil {
		return err
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		fmt.Fprintln(stdout)
	}
	return nil
}

func mutate(ctx context.Context, store mesh.Store, cfg cliConfig, stdin io.Reader, stdout io.Writer, edit func([]byte) ([]byte, error)) error {
	opts := mesh.ApplyOptions{
		Yes:    cfg.yes,
		DryRun: cfg.dryRun,
		Out:    stdout,
		Confirm: func(string) (bool, error) {
			fmt.Fprint(stdout, "Apply these changes? [y/N] ")
			line, err := bufio.NewReader(stdin).ReadString('\n')
			if err != nil && len(line) == 0 {
				if err == io.EOF {
					return false, nil
				}
				return false, err
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				return true, nil
			}
			return false, nil
		},
	}
	res, err := mesh.Apply(ctx, store, edit, opts)
	if err != nil {
		return err
	}
	switch {
	case !res.Changed:
		fmt.Fprintln(stdout, "No changes.")
	case !res.Applied:
		if cfg.dryRun {
			fmt.Fprintln(stdout, "Dry run: no changes applied.")
		} else {
			fmt.Fprintln(stdout, "Aborted.")
		}
	default:
		fmt.Fprintf(stdout, "Backup: %s\n", res.Backup)
		if res.Validated {
			fmt.Fprintln(stdout, "Validated: OK")
			if out := strings.TrimSpace(res.ValidationOutput); out != "" {
				fmt.Fprintln(stdout, out)
			}
		} else {
			fmt.Fprintln(stdout, "Validated: skipped (local file mode)")
		}
		if res.Reloaded {
			fmt.Fprintln(stdout, "Reloaded: OK")
			if out := strings.TrimSpace(res.ReloadOutput); out != "" {
				fmt.Fprintln(stdout, out)
			}
		}
	}
	return nil
}

// extractFlags pulls --flags out of args wherever they appear, so commands
// like "service edit <name> --upstream <upstream>" work as documented.
func extractFlags(args []string, specs map[string]bool) ([]string, map[string]string, error) {
	var pos []string
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "--") {
			pos = append(pos, arg)
			continue
		}
		name, value := arg, ""
		hasInlineValue := false
		if eq := strings.Index(arg, "="); eq >= 0 {
			name, value = arg[:eq], arg[eq+1:]
			hasInlineValue = true
		}
		takesValue, ok := specs[name]
		if !ok {
			return nil, nil, fmt.Errorf("unknown flag %s", name)
		}
		if !takesValue {
			if hasInlineValue {
				return nil, nil, fmt.Errorf("flag %s takes no value", name)
			}
			values[name] = "true"
			continue
		}
		if !hasInlineValue {
			i++
			if i >= len(args) {
				return nil, nil, fmt.Errorf("flag %s needs a value", name)
			}
			value = args[i]
		}
		values[name] = value
	}
	return pos, values, nil
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  mesh [--host user@host] [--file path] service <command> [args] [flags]

Commands:
  add <upstream> <name>          Add a mesh reverse-proxy entry
  list                          List hostnames and upstreams
  show <name>                   Show one entry's Caddyfile block
  edit <name> --upstream <up>    Change an entry's upstream
  remove <name>                 Remove an entry

Flags:
  --host user@host   SSH target (default core@10.64.0.3, env MESH_HOST)
  --file path        Operate on a local file instead of SSH
  --yes              Apply without confirmation
  --dry-run          Show the diff without applying

Names may be a prefix (homeassistant) or a full host
(homeassistant.mesh.homelabb.cc). Upstreams may be host, host:port,
http://host:port or https://host:port.
`)
}
