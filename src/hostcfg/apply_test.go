package hostcfg

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixedNow() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

type fakeStore struct {
	data        []byte
	reads       int
	onRead      func(n int, s *fakeStore)
	readErr     error
	writeErr    error
	backupErr   error
	restoreErr  error
	validateErr error
	reloadErr   error
	backupPath  string

	writes         [][]byte
	restores       []string
	backupContent  []byte
	validationRuns int
	reloadRuns     int
}

func (s *fakeStore) Describe() string { return "fake" }

func (s *fakeStore) Read(context.Context) ([]byte, error) {
	s.reads++
	if s.onRead != nil {
		s.onRead(s.reads, s)
	}
	if s.readErr != nil {
		return nil, s.readErr
	}
	return append([]byte{}, s.data...), nil
}

func (s *fakeStore) Write(_ context.Context, data []byte) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	s.writes = append(s.writes, append([]byte{}, data...))
	s.data = append([]byte{}, data...)
	return nil
}

func (s *fakeStore) Backup(_ context.Context, stamp string) (string, error) {
	if s.backupErr != nil {
		return "", s.backupErr
	}
	s.backupContent = append([]byte{}, s.data...)
	if s.backupPath != "" {
		return s.backupPath, nil
	}
	return "fake.bak-" + stamp, nil
}

func (s *fakeStore) Restore(_ context.Context, backup string) error {
	if s.restoreErr != nil {
		return s.restoreErr
	}
	s.restores = append(s.restores, backup)
	s.data = append([]byte{}, s.backupContent...)
	return nil
}

func (s *fakeStore) Validate(context.Context) (string, error) {
	s.validationRuns++
	if s.validateErr != nil {
		return "validation output", s.validateErr
	}
	return "validation output", nil
}

func (s *fakeStore) Reload(context.Context) (string, error) {
	s.reloadRuns++
	if s.reloadErr != nil {
		return "reload output", s.reloadErr
	}
	return "reload output", nil
}

func editNotes(old []byte) ([]byte, error) {
	return Parse(old).EditHost("notes.mesh.homelabb.cc", "10.0.0.9:9999")
}

func TestApplySuccess(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || !res.Applied || !res.Validated || !res.Reloaded {
		t.Errorf("result = %+v", res)
	}
	if res.Backup != "fake.bak-20260102T030405Z" {
		t.Errorf("backup = %q", res.Backup)
	}
	if len(store.writes) != 1 {
		t.Fatalf("writes = %d, want 1", len(store.writes))
	}
	if !bytes.Contains(store.data, []byte("reverse_proxy http://10.0.0.9:9999")) {
		t.Errorf("new contents missing the edited dial:\n%s", store.data)
	}
	if store.validationRuns != 1 || store.reloadRuns != 1 {
		t.Errorf("validate/reload runs = %d/%d", store.validationRuns, store.reloadRuns)
	}
}

func TestApplyValidationFailureRestoresBackup(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture, validateErr: errors.New("invalid config")}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err == nil || !strings.Contains(err.Error(), "validation failed") {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), res.Backup) {
		t.Errorf("error does not mention backup %q: %v", res.Backup, err)
	}
	if len(store.restores) != 1 || store.restores[0] != res.Backup {
		t.Errorf("restores = %v, want [%s]", store.restores, res.Backup)
	}
	if !bytes.Equal(store.data, fixture) {
		t.Error("file was not restored to the original contents")
	}
	if store.reloadRuns != 0 {
		t.Error("reload ran after a failed validation")
	}
}

func TestApplyRefusesWhenFileChanged(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture}
	store.onRead = func(n int, s *fakeStore) {
		if n == 2 {
			s.data = append(s.data, []byte("# someone else edited this\n")...)
		}
	}
	_, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err == nil || !strings.Contains(err.Error(), "changed since it was read") {
		t.Fatalf("error = %v", err)
	}
	if len(store.writes) != 0 {
		t.Errorf("writes = %d, want 0", len(store.writes))
	}
	if store.reads != 2 {
		t.Errorf("reads = %d, want 2", store.reads)
	}
}

func TestApplyDryRun(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{DryRun: true, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Applied {
		t.Errorf("result = %+v", res)
	}
	if res.Diff == "" {
		t.Error("dry run produced no diff")
	}
	if len(store.writes) != 0 || store.validationRuns != 0 {
		t.Error("dry run wrote or validated")
	}
}

func TestApplyCancelled(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{
		Confirm: func(string) (bool, error) { return false, nil },
		Now:     fixedNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Applied {
		t.Errorf("result = %+v", res)
	}
	if len(store.writes) != 0 {
		t.Error("cancelled apply wrote the file")
	}
}

func TestApplyNoChanges(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture}
	res, err := Apply(context.Background(), store, func(old []byte) ([]byte, error) { return old, nil }, ApplyOptions{Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || res.Applied {
		t.Errorf("result = %+v", res)
	}
	if len(store.writes) != 0 {
		t.Error("no-op apply wrote the file")
	}
}

func TestApplyWriteFailureRestores(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture, writeErr: errors.New("disk full")}
	_, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("error = %v", err)
	}
	if len(store.restores) != 1 {
		t.Errorf("restores = %v, want one", store.restores)
	}
}

func TestApplyReloadFailureKeepsFile(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture, reloadErr: errors.New("caddy is down")}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err == nil || !strings.Contains(err.Error(), "reload failed") {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), res.Backup) {
		t.Errorf("error does not mention backup: %v", err)
	}
	if len(store.restores) != 0 {
		t.Errorf("reload failure restored the file: %v", store.restores)
	}
	if !res.Validated || res.Reloaded {
		t.Errorf("result = %+v", res)
	}
}

func TestApplyMutateError(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &fakeStore{data: fixture}
	_, err := Apply(context.Background(), store, func([]byte) ([]byte, error) {
		return nil, errors.New("nope")
	}, ApplyOptions{Yes: true})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("error = %v", err)
	}
	if len(store.writes) != 0 {
		t.Error("mutate error still wrote the file")
	}
}

type candidateStore struct {
	*fakeStore
	candidateCalls        int
	candidateErr          error
	candidateData         []byte
	wroteBeforeValidation bool
}

func (s *candidateStore) ValidateCandidate(_ context.Context, candidate []byte) (string, error) {
	s.candidateCalls++
	s.candidateData = append([]byte{}, candidate...)
	if len(s.writes) > 0 {
		s.wroteBeforeValidation = true
	}
	if s.candidateErr != nil {
		return "", s.candidateErr
	}
	return "candidate ok", nil
}

func TestApplyValidatesCandidateBeforeWriting(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &candidateStore{fakeStore: &fakeStore{data: fixture}}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if store.candidateCalls != 1 {
		t.Errorf("candidateCalls = %d, want 1", store.candidateCalls)
	}
	if store.wroteBeforeValidation {
		t.Error("file was written before candidate validation")
	}
	if len(store.writes) != 1 {
		t.Errorf("writes = %d, want 1", len(store.writes))
	}
	if store.validationRuns != 0 {
		t.Errorf("post-write validation ran %d times, want 0", store.validationRuns)
	}
	if !res.Validated || !res.Applied || !res.Reloaded {
		t.Errorf("result = %+v", res)
	}
}

func TestApplyCandidateValidationFailureLeavesFileUntouched(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	store := &candidateStore{
		fakeStore:    &fakeStore{data: fixture},
		candidateErr: errors.New("candidate is invalid"),
	}
	_, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err == nil || !strings.Contains(err.Error(), "candidate is invalid") {
		t.Fatalf("error = %v", err)
	}
	if len(store.writes) != 0 {
		t.Error("candidate failure still wrote the file")
	}
	if len(store.restores) != 0 {
		t.Error("candidate failure needed a restore")
	}
	if !bytes.Equal(store.data, fixture) {
		t.Error("candidate failure changed the file")
	}
}

func TestLocalStoreApply(t *testing.T) {
	fixture := loadFixture(t, "50-mesh.caddyfile")
	dir := t.TempDir()
	path := filepath.Join(dir, "50-mesh.caddyfile")
	if err := os.WriteFile(path, fixture, 0o640); err != nil {
		t.Fatal(err)
	}
	store := &LocalStore{Path: path}
	res, err := Apply(context.Background(), store, editNotes, ApplyOptions{Yes: true, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Applied || res.Validated || res.Reloaded {
		t.Errorf("result = %+v", res)
	}
	if res.Backup != path+".bak-20260102T030405Z" {
		t.Errorf("backup = %q", res.Backup)
	}
	backup, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(backup, fixture) {
		t.Error("backup does not hold the original contents")
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(updated, []byte("reverse_proxy http://10.0.0.9:9999")) {
		t.Error("local file was not updated")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}

	// A second backup with the same timestamp must not overwrite the first.
	second, err := store.Backup(context.Background(), "20260102T030405Z")
	if err != nil {
		t.Fatal(err)
	}
	if second != res.Backup+"-1" {
		t.Errorf("second backup = %q, want %q", second, res.Backup+"-1")
	}

	if err := store.Restore(context.Background(), res.Backup); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, fixture) {
		t.Error("restore did not bring back the original contents")
	}
}

func TestLocalStoreValidateUnsupported(t *testing.T) {
	store := &LocalStore{Path: filepath.Join(t.TempDir(), "x")}
	if _, err := store.Validate(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Validate error = %v", err)
	}
	if _, err := store.Reload(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Reload error = %v", err)
	}
}
