package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func newLogIngestTestService(t *testing.T, maxUpload int64) (*LogIngestService, string) {
	t.Helper()
	dir := t.TempDir()
	return NewLogIngestService(&config.Config{LogIngest: config.LogIngestConfig{
		Enabled:        true,
		Dir:            dir,
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   1024,
		MaxUploadBytes: maxUpload,
	}}), dir
}

func TestLogIngestServiceAppendsRawBytes(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 1024)
	payload := []byte("第一行\n{\"level\":\"error\"}\nstack line\nno trailing newline")

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader(payload))
	require.NoError(t, err)
	require.NotNil(t, upload)
	t.Cleanup(func() { _ = upload.Cleanup() })

	written, err := svc.CommitUpload(context.Background(), upload)
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)), written)

	got, err := os.ReadFile(filepath.Join(dir, "info.log"))
	require.NoError(t, err)
	require.Equal(t, payload, got)
	require.NoError(t, upload.Cleanup())
}

func TestLogIngestServiceRejectsOversizeBeforeAppending(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 4)
	activePath := filepath.Join(dir, "info.log")
	require.NoError(t, os.WriteFile(activePath, []byte("prefix"), 0o640))

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("12345")))
	require.ErrorIs(t, err, ErrLogIngestTooLarge)
	require.Nil(t, upload)

	got, readErr := os.ReadFile(activePath)
	require.NoError(t, readErr)
	require.Equal(t, []byte("prefix"), got)
}

func TestLogIngestServiceRejectsUploadLargerThanFileLimit(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 8)
	svc.cfg.MaxFileBytes = 4

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("12345")))
	require.ErrorIs(t, err, ErrLogIngestTooLarge)
	require.Nil(t, upload)
	_, statErr := os.Stat(filepath.Join(dir, "info.log"))
	require.True(t, os.IsNotExist(statErr))
}

func TestLogIngestServiceReadFailureDoesNotTouchActiveFile(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 1024)
	activePath := filepath.Join(dir, "info.log")
	require.NoError(t, os.WriteFile(activePath, []byte("prefix"), 0o640))
	reader := io.MultiReader(bytes.NewReader([]byte("partial")), errorReader{})

	upload, err := svc.StageUpload(context.Background(), reader)
	require.ErrorIs(t, err, ErrLogIngestStorageUnavailable)
	require.Nil(t, upload)

	got, readErr := os.ReadFile(activePath)
	require.NoError(t, readErr)
	require.Equal(t, []byte("prefix"), got)
	matches, globErr := filepath.Glob(filepath.Join(dir, ".log-ingest-*"))
	require.NoError(t, globErr)
	require.Empty(t, matches)
}

func TestLogIngestServiceRotatesAtConfiguredLimit(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 32)
	svc.cfg.MaxFileBytes = 10
	activePath := filepath.Join(dir, "info.log")
	backupPath := filepath.Join(dir, "info.log.1")
	require.NoError(t, os.WriteFile(activePath, []byte("12345678"), 0o640))
	require.NoError(t, os.WriteFile(backupPath, []byte("old-backup"), 0o640))

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("abcd")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = upload.Cleanup() })
	written, err := svc.CommitUpload(context.Background(), upload)
	require.NoError(t, err)
	require.Equal(t, int64(4), written)

	backup, err := os.ReadFile(backupPath)
	require.NoError(t, err)
	require.Equal(t, []byte("12345678"), backup)
	active, err := os.ReadFile(activePath)
	require.NoError(t, err)
	require.Equal(t, []byte("abcd"), active)
	require.LessOrEqual(t, int64(len(active)), svc.cfg.MaxFileBytes)
	require.NoError(t, upload.Cleanup())

	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name())
	}
	require.ElementsMatch(t, []string{"info.log", "info.log.1"}, names)
}

func TestLogIngestServiceDoesNotRotateAtExactLimit(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 32)
	svc.cfg.MaxFileBytes = 10
	activePath := filepath.Join(dir, "info.log")
	require.NoError(t, os.WriteFile(activePath, []byte("12345678"), 0o640))

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("ab")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = upload.Cleanup() })
	_, err = svc.CommitUpload(context.Background(), upload)
	require.NoError(t, err)

	active, err := os.ReadFile(activePath)
	require.NoError(t, err)
	require.Equal(t, []byte("12345678ab"), active)
	_, err = os.Stat(filepath.Join(dir, "info.log.1"))
	require.True(t, os.IsNotExist(err))
}

func TestLogIngestServiceContinuesExistingFileAfterRestart(t *testing.T) {
	_, dir := newLogIngestTestService(t, 32)
	activePath := filepath.Join(dir, "info.log")
	require.NoError(t, os.WriteFile(activePath, []byte("before-restart\n"), 0o640))

	restarted := NewLogIngestService(&config.Config{LogIngest: config.LogIngestConfig{
		Enabled:        true,
		Dir:            dir,
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   1024,
		MaxUploadBytes: 1024,
	}})
	upload, err := restarted.StageUpload(context.Background(), bytes.NewReader([]byte("after-restart")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = upload.Cleanup() })
	_, err = restarted.CommitUpload(context.Background(), upload)
	require.NoError(t, err)

	active, err := os.ReadFile(activePath)
	require.NoError(t, err)
	require.Equal(t, []byte("before-restart\nafter-restart"), active)
}

func TestLogIngestServiceSerializesConcurrentCommits(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 1024)
	svc.cfg.MaxFileBytes = 1 << 20

	const count = 12
	payloadSize := 128
	payloads := make([][]byte, 0, count)
	var wait sync.WaitGroup
	errs := make(chan error, count)
	for index := 0; index < count; index++ {
		payload := bytes.Repeat([]byte{byte('a' + index)}, payloadSize)
		payloads = append(payloads, payload)
		wait.Add(1)
		go func() {
			defer wait.Done()
			upload, err := svc.StageUpload(context.Background(), bytes.NewReader(payload))
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = upload.Cleanup() }()
			_, err = svc.CommitUpload(context.Background(), upload)
			if err != nil {
				errs <- err
			}
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "info.log"))
	require.NoError(t, err)
	require.Len(t, data, count*payloadSize)
	seen := make(map[byte]bool, count)
	for offset := 0; offset < len(data); offset += payloadSize {
		chunk := data[offset : offset+payloadSize]
		require.Equal(t, chunk[0], chunk[len(chunk)-1])
		seen[chunk[0]] = true
	}
	require.Len(t, seen, count)
}

func TestLogIngestServiceRejectsLowDiskSpaceBeforeAppending(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 32)
	svc.cfg.MinFreeBytes = 100
	svc.diskFree = func(string) (uint64, error) { return 99, nil }
	activePath := filepath.Join(dir, "info.log")
	require.NoError(t, os.WriteFile(activePath, []byte("prefix"), 0o640))

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("new")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = upload.Cleanup() })
	_, err = svc.CommitUpload(context.Background(), upload)
	require.ErrorIs(t, err, ErrLogIngestInsufficientStorage)

	active, readErr := os.ReadFile(activePath)
	require.NoError(t, readErr)
	require.Equal(t, []byte("prefix"), active)
}

func TestLogIngestServiceReportsSyncFailure(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 32)
	svc.openWrite = func(path string, flag int, mode os.FileMode) (logIngestWritableFile, error) {
		file, err := os.OpenFile(path, flag, mode)
		if err != nil {
			return nil, err
		}
		return &logIngestSyncFailure{File: file}, nil
	}

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("content")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = upload.Cleanup() })
	_, err = svc.CommitUpload(context.Background(), upload)
	require.ErrorIs(t, err, ErrLogIngestStorageUnavailable)

	_, statErr := os.Stat(filepath.Join(dir, "info.log"))
	require.NoError(t, statErr)
}

func TestLogIngestServiceRenameFailurePreservesActiveLog(t *testing.T) {
	svc, dir := newLogIngestTestService(t, 32)
	svc.cfg.MaxFileBytes = 5
	activePath := filepath.Join(dir, "info.log")
	require.NoError(t, os.WriteFile(activePath, []byte("12345"), 0o640))
	svc.rename = func(string, string) error { return fmt.Errorf("rename blocked") }

	upload, err := svc.StageUpload(context.Background(), bytes.NewReader([]byte("a")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = upload.Cleanup() })
	_, err = svc.CommitUpload(context.Background(), upload)
	require.ErrorIs(t, err, ErrLogIngestStorageUnavailable)

	active, readErr := os.ReadFile(activePath)
	require.NoError(t, readErr)
	require.Equal(t, []byte("12345"), active)
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("upload interrupted")
}

type logIngestSyncFailure struct {
	*os.File
}

func (f *logIngestSyncFailure) Sync() error {
	return errors.New("sync failed")
}
