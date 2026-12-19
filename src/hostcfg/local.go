package hostcfg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// LocalStore operates on a Caddyfile on the local filesystem. Validation and
// reload are not available, so Apply only writes the file and its backup.
type LocalStore struct {
	Path string
	// CreateIfMissing makes Read treat a missing file as empty content, so a
	// managed fragment can be created on first write.
	CreateIfMissing bool
}

func (s *LocalStore) Describe() string { return s.Path }

func (s *LocalStore) Read(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if s.CreateIfMissing && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", s.Path, err)
	}
	return data, nil
}

// Write replaces the file atomically, preserving its permissions.
func (s *LocalStore) Write(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(s.Path); err == nil {
		mode = info.Mode().Perm()
	}
	dir := filepath.Dir(s.Path)
	tmp, err := os.CreateTemp(dir, ".mesh-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", s.Path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", s.Path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", s.Path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", s.Path, err)
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("write %s: %w", s.Path, err)
	}
	return nil
}

func (s *LocalStore) Backup(ctx context.Context, stamp string) (string, error) {
	data, err := s.Read(ctx)
	if err != nil {
		return "", err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(s.Path); err == nil {
		mode = info.Mode().Perm()
	}
	base := s.Path + ".bak-" + stamp
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
		f, err := os.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("create backup %s: %w", candidate, err)
		}
		_, writeErr := f.Write(data)
		closeErr := f.Close()
		if writeErr != nil {
			os.Remove(candidate)
			return "", fmt.Errorf("create backup %s: %w", candidate, writeErr)
		}
		if closeErr != nil {
			return "", fmt.Errorf("create backup %s: %w", candidate, closeErr)
		}
		return candidate, nil
	}
}

func (s *LocalStore) Restore(ctx context.Context, backup string) error {
	data, err := os.ReadFile(backup)
	if err != nil {
		return fmt.Errorf("restore %s from %s: %w", s.Path, backup, err)
	}
	if err := s.Write(ctx, data); err != nil {
		return fmt.Errorf("restore %s from %s: %w", s.Path, backup, err)
	}
	return nil
}

func (s *LocalStore) Validate(context.Context) (string, error) { return "", ErrUnsupported }
func (s *LocalStore) Reload(context.Context) (string, error)   { return "", ErrUnsupported }
