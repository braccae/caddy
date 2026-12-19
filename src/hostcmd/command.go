// Package hostcmd implements the add-host and remove-host subcommands of the
// custom Caddy build.
package hostcmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/caddyserver/caddy/v2"
	caddycmd "github.com/caddyserver/caddy/v2/cmd"

	"caddy/hostcfg"
)

// DefaultFragment is the managed Caddyfile fragment edited by the commands.
const DefaultFragment = "/caddyfile.d/60-managed.caddyfile"

// Options are the inputs shared by add-host and remove-host.
type Options struct {
	File    string
	Config  string
	Admin   string
	Imports []string
	Yes     bool
	DryRun  bool
	In      io.Reader
	Out     io.Writer
	Now     func() time.Time
}

func (o *Options) setDefaults() {
	if o.File == "" {
		o.File = DefaultFragment
	}
	if o.Config == "" {
		o.Config = DefaultConfigPath()
	}
	if o.In == nil {
		o.In = os.Stdin
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Now == nil {
		o.Now = time.Now
	}
}

// AddHost adds a block for host to the managed fragment, or updates only the
// upstream if the block already exists. Ambiguous duplicates are refused.
func AddHost(ctx context.Context, host, upstream string, opts Options, backend Backend) error {
	opts.setDefaults()
	if backend == nil {
		backend = DefaultBackend{}
	}
	h, err := hostcfg.NormalizeHost(host)
	if err != nil {
		return err
	}
	up, err := hostcfg.NormalizeUpstream(upstream)
	if err != nil {
		return err
	}
	imports, err := normalizeImports(opts.Imports)
	if err != nil {
		return err
	}
	store := newManagedStore(opts, backend)
	res, err := hostcfg.Apply(ctx, store, func(old []byte) ([]byte, error) {
		return hostcfg.Parse(old).UpsertHost(h, up, imports)
	}, applyOptions(opts))
	if err != nil {
		return err
	}
	report(opts.Out, res, opts.DryRun)
	return nil
}

// RemoveHost deletes the block for host from the managed fragment.
func RemoveHost(ctx context.Context, host string, opts Options, backend Backend) error {
	opts.setDefaults()
	if backend == nil {
		backend = DefaultBackend{}
	}
	h, err := hostcfg.NormalizeHost(host)
	if err != nil {
		return err
	}
	store := newManagedStore(opts, backend)
	res, err := hostcfg.Apply(ctx, store, func(old []byte) ([]byte, error) {
		return hostcfg.Parse(old).RemoveHost(h)
	}, applyOptions(opts))
	if err != nil {
		return err
	}
	report(opts.Out, res, opts.DryRun)
	return nil
}

func normalizeImports(imports []string) ([]string, error) {
	out := make([]string, 0, len(imports))
	for _, imp := range imports {
		imp = strings.TrimSpace(imp)
		if imp == "" {
			continue
		}
		if strings.ContainsAny(imp, "\r\n") {
			return nil, fmt.Errorf("invalid import %q: must be a single line", imp)
		}
		if !strings.HasPrefix(imp, "import ") {
			imp = "import " + imp
		}
		out = append(out, imp)
	}
	return out, nil
}

func applyOptions(opts Options) hostcfg.ApplyOptions {
	return hostcfg.ApplyOptions{
		Yes:    opts.Yes,
		DryRun: opts.DryRun,
		Out:    opts.Out,
		Now:    opts.Now,
		Confirm: func(string) (bool, error) {
			fmt.Fprint(opts.Out, "Apply these changes? [y/N] ")
			line, err := bufio.NewReader(opts.In).ReadString('\n')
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
}

func report(w io.Writer, res hostcfg.ApplyResult, dryRun bool) {
	switch {
	case !res.Changed:
		fmt.Fprintln(w, "No changes.")
	case !res.Applied:
		if dryRun {
			fmt.Fprintln(w, "Dry run: no changes applied.")
		} else {
			fmt.Fprintln(w, "Aborted.")
		}
	default:
		fmt.Fprintf(w, "Backup: %s\n", res.Backup)
		fmt.Fprintln(w, "Validated: OK")
		fmt.Fprintf(w, "Reloaded: %s\n", res.ReloadOutput)
	}
}

// managedStore adds full-config validation and admin API reload to the local
// fragment file edited by hostcfg.Apply.
type managedStore struct {
	*hostcfg.LocalStore
	backend    Backend
	configFile string
	admin      string
	configJSON []byte
	validated  bool
}

func newManagedStore(opts Options, backend Backend) *managedStore {
	return &managedStore{
		LocalStore: &hostcfg.LocalStore{Path: opts.File, CreateIfMissing: true},
		backend:    backend,
		configFile: opts.Config,
		admin:      opts.Admin,
	}
}

// ValidateCandidate adapts and validates the full config against the proposed
// fragment without touching the live file.
func (s *managedStore) ValidateCandidate(ctx context.Context, candidate []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	body, cleanup, err := stageConfig(s.configFile, s.Path, candidate)
	if err != nil {
		return "", err
	}
	defer cleanup()
	configJSON, err := s.backend.Validate(s.configFile, body)
	if err != nil {
		return "", fmt.Errorf("validating %s: %w", s.configFile, err)
	}
	s.configJSON = configJSON
	s.validated = true
	return "OK", nil
}

// Validate validates the live fragment. Apply normally calls
// ValidateCandidate before writing, so this is only a fallback.
func (s *managedStore) Validate(ctx context.Context) (string, error) {
	if s.validated {
		return "OK", nil
	}
	data, err := s.LocalStore.Read(ctx)
	if err != nil {
		return "", err
	}
	return s.ValidateCandidate(ctx, data)
}

func (s *managedStore) Reload(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	adminAddr, err := caddycmd.DetermineAdminAPIAddress(s.admin, s.configJSON, s.configFile, "caddyfile")
	if err != nil {
		return "", fmt.Errorf("determining admin API address: %w", err)
	}
	// Caddy starts the new config before swapping the running one, so a failed
	// /load keeps the old config; no need to reload an unchanged config.
	if running, err := s.backend.RunningConfig(adminAddr); err == nil && configEqual(running, s.configJSON) {
		return adminAddr + " (config unchanged; reload skipped)", nil
	}
	if err := s.backend.Reload(adminAddr, s.configFile, s.configJSON); err != nil {
		return adminAddr, fmt.Errorf("reloading via %s: %w", adminAddr, err)
	}
	return adminAddr, nil
}

// configEqual compares two JSON configs semantically.
func configEqual(a, b []byte) bool {
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	return reflect.DeepEqual(av, bv)
}

var registerOnce sync.Once

// Register adds the commands to caddycmd. Calling it more than once is safe.
func Register() {
	registerOnce.Do(func() {
		caddycmd.RegisterCommand(caddycmd.Command{
			Name:  "add-host",
			Usage: "<upstream> <host> [--file <path>] [--config <path>] [--import <snippet>] [--admin <addr>] [--yes] [--dry-run]",
			Short: "Adds or updates a reverse proxy host in a managed Caddyfile fragment",
			Long: `
Adds a reverse proxy site block for <host> to a managed Caddyfile fragment,
or updates only its upstream when the block already exists.

<upstream> may be host, host:port, http://host[:port] or https://host[:port];
a bare host[:port] gets an http:// scheme. --import may be repeated to add
snippet imports (for example --import mesh_tls) to a newly created block.

The fragment defaults to /caddyfile.d/60-managed.caddyfile. After editing it,
the full config is adapted from --config and validated in-process; if that
fails the fragment is restored from its dated backup. A valid config is then
reloaded through the admin API (/load).
`,
			CobraFunc: func(cmd *cobra.Command) {
				addCommonFlags(cmd)
				cmd.Flags().StringArray("import", nil, "Snippet to import in a new host block (repeatable)")
				cmd.Args = cobra.ExactArgs(2)
				cmd.RunE = caddycmd.WrapCommandFuncForCobra(runAddHost)
			},
		})

		caddycmd.RegisterCommand(caddycmd.Command{
			Name:  "remove-host",
			Usage: "<host> [--file <path>] [--config <path>] [--admin <addr>] [--yes] [--dry-run]",
			Short: "Removes a reverse proxy host from a managed Caddyfile fragment",
			Long: `
Removes the site block for <host> from a managed Caddyfile fragment and then
validates and reloads the full config, restoring the fragment if validation
fails.
`,
			CobraFunc: func(cmd *cobra.Command) {
				addCommonFlags(cmd)
				cmd.Args = cobra.ExactArgs(1)
				cmd.RunE = caddycmd.WrapCommandFuncForCobra(runRemoveHost)
			},
		})
	})
}

func addCommonFlags(cmd *cobra.Command) {
	cmd.Flags().String("file", DefaultFragment, "Managed Caddyfile fragment to edit")
	cmd.Flags().String("config", DefaultConfigPath(), "Main Caddyfile used to validate and reload the full config")
	cmd.Flags().String("admin", "", "Admin API address (default from the config, else localhost:2019)")
	cmd.Flags().Bool("yes", false, "Apply without confirmation")
	cmd.Flags().Bool("dry-run", false, "Only preview the diff")
}

func flagsToOptions(fl caddycmd.Flags) Options {
	return Options{
		File:   fl.String("file"),
		Config: fl.String("config"),
		Admin:  fl.String("admin"),
		Yes:    fl.Bool("yes"),
		DryRun: fl.Bool("dry-run"),
	}
}

func runAddHost(fl caddycmd.Flags) (int, error) {
	opts := flagsToOptions(fl)
	imports, err := fl.FlagSet.GetStringArray("import")
	if err != nil {
		return caddy.ExitCodeFailedStartup, err
	}
	opts.Imports = imports
	if err := AddHost(context.Background(), fl.Arg(1), fl.Arg(0), opts, nil); err != nil {
		return caddy.ExitCodeFailedStartup, err
	}
	return caddy.ExitCodeSuccess, nil
}

func runRemoveHost(fl caddycmd.Flags) (int, error) {
	opts := flagsToOptions(fl)
	if err := RemoveHost(context.Background(), fl.Arg(0), opts, nil); err != nil {
		return caddy.ExitCodeFailedStartup, err
	}
	return caddy.ExitCodeSuccess, nil
}
