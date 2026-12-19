package hostcfg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// ErrUnsupported is returned by a Store operation that does not apply, such
// as validation when working on a local file.
var ErrUnsupported = errors.New("operation not supported")

// Store is the file (and optionally Caddy) backend used by Apply.
type Store interface {
	// Describe names the target in messages and diffs.
	Describe() string
	Read(ctx context.Context) ([]byte, error)
	Write(ctx context.Context, data []byte) error
	// Backup saves the current contents and returns the backup path.
	Backup(ctx context.Context, stamp string) (string, error)
	Restore(ctx context.Context, backup string) error
	// Validate and Reload may return ErrUnsupported.
	Validate(ctx context.Context) (output string, err error)
	Reload(ctx context.Context) (output string, err error)
}

// CandidateValidator is an optional Store capability: it validates proposed
// contents before they replace the live file. It must not modify the live
// file, and the Store's Write must replace the file atomically, so a crash can
// never leave an invalid file behind.
type CandidateValidator interface {
	ValidateCandidate(ctx context.Context, candidate []byte) (output string, err error)
}

// ApplyOptions controls Apply.
type ApplyOptions struct {
	Yes     bool
	DryRun  bool
	Confirm func(diff string) (bool, error)
	Out     io.Writer
	Now     func() time.Time
}

// ApplyResult reports what Apply did.
type ApplyResult struct {
	Changed          bool
	Applied          bool
	Diff             string
	Backup           string
	Validated        bool
	Reloaded         bool
	ValidationOutput string
	ReloadOutput     string
}

// Apply reads the target, applies mutate to its contents, previews the diff,
// asks for confirmation and then writes the result with a backup, validation
// and reload. If validation fails the backup is restored.
func Apply(ctx context.Context, store Store, mutate func([]byte) ([]byte, error), opts ApplyOptions) (ApplyResult, error) {
	var res ApplyResult
	if opts.Now == nil {
		opts.Now = time.Now
	}

	oldData, err := store.Read(ctx)
	if err != nil {
		return res, err
	}
	newData, err := mutate(oldData)
	if err != nil {
		return res, err
	}
	res.Changed = !bytes.Equal(oldData, newData)
	if !res.Changed {
		return res, nil
	}
	res.Diff = UnifiedDiff(store.Describe(), store.Describe()+" (proposed)", oldData, newData)
	if opts.Out != nil && res.Diff != "" {
		fmt.Fprint(opts.Out, res.Diff)
	}
	if opts.DryRun {
		return res, nil
	}
	if !opts.Yes {
		ok := false
		if opts.Confirm != nil {
			ok, err = opts.Confirm(res.Diff)
			if err != nil {
				return res, err
			}
		}
		if !ok {
			return res, nil
		}
	}

	// Validate the candidate before it replaces the live file when the store
	// supports it; a failed validation then leaves the live file untouched.
	if cv, ok := store.(CandidateValidator); ok {
		validation, err := cv.ValidateCandidate(ctx, newData)
		if err != nil {
			return res, fmt.Errorf("validation failed: %w", err)
		}
		res.Validated = true
		res.ValidationOutput = validation
	}

	// Refuse to overwrite a file that changed after it was read.
	current, err := store.Read(ctx)
	if err != nil {
		return res, err
	}
	if !bytes.Equal(current, oldData) {
		return res, fmt.Errorf("%s changed since it was read; refusing to write (re-run the command)", store.Describe())
	}

	backup, err := store.Backup(ctx, opts.Now().UTC().Format("20060102T150405Z"))
	if err != nil {
		return res, err
	}
	res.Backup = backup

	if err := store.Write(ctx, newData); err != nil {
		if restoreErr := store.Restore(ctx, backup); restoreErr != nil {
			return res, fmt.Errorf("write failed: %w (restoring %s also failed: %v)", err, backup, restoreErr)
		}
		return res, fmt.Errorf("write failed: %w (restored %s)", err, backup)
	}
	res.Applied = true

	if !res.Validated {
		validation, err := store.Validate(ctx)
		switch {
		case errors.Is(err, ErrUnsupported):
			// Nothing to validate against in local file mode.
			return res, nil
		case err != nil:
			res.ValidationOutput = validation
			detail := strings.TrimSpace(validation)
			if restoreErr := store.Restore(ctx, backup); restoreErr != nil {
				return res, fmt.Errorf("validation failed: %w: %s (restoring %s also failed: %v)", err, detail, backup, restoreErr)
			}
			if detail != "" {
				return res, fmt.Errorf("validation failed: %w: %s (restored %s)", err, detail, backup)
			}
			return res, fmt.Errorf("validation failed: %w (restored %s)", err, backup)
		}
		res.Validated = true
		res.ValidationOutput = validation
	}

	reload, err := store.Reload(ctx)
	switch {
	case errors.Is(err, ErrUnsupported):
		return res, nil
	case err != nil:
		res.ReloadOutput = reload
		detail := strings.TrimSpace(reload)
		if detail != "" {
			return res, fmt.Errorf("reload failed: %w: %s (the config is valid; backup is %s)", err, detail, backup)
		}
		return res, fmt.Errorf("reload failed: %w (the config is valid; backup is %s)", err, backup)
	}
	res.Reloaded = true
	res.ReloadOutput = reload
	return res, nil
}
