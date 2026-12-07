package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/shirou/gopsutil/v4/disk"
)

var (
	// ErrLogIngestTooLarge indicates that an uploaded file exceeds the configured limit.
	ErrLogIngestTooLarge = errors.New("log ingest upload too large")
	// ErrLogIngestStorageUnavailable indicates a local staging or append failure.
	ErrLogIngestStorageUnavailable = errors.New("log ingest storage unavailable")
	// ErrLogIngestInsufficientStorage indicates that free disk space is below the configured floor.
	ErrLogIngestInsufficientStorage = errors.New("log ingest insufficient storage")
)

// LogIngestService stages complete uploads before appending their raw bytes to the active log file.
type LogIngestService struct {
	cfg config.LogIngestConfig
	mu  sync.Mutex

	diskFree  func(string) (uint64, error)
	statFile  func(string) (os.FileInfo, error)
	remove    func(string) error
	rename    func(string, string) error
	openWrite func(string, int, os.FileMode) (logIngestWritableFile, error)
}

type logIngestWritableFile interface {
	io.Writer
	Sync() error
	Close() error
	Chmod(os.FileMode) error
}

// StagedLogUpload is a complete upload stored outside the active log file.
type StagedLogUpload struct {
	path string
	size int64
}

func NewLogIngestService(cfg *config.Config) *LogIngestService {
	if cfg == nil {
		return &LogIngestService{}
	}
	return &LogIngestService{
		cfg:      cfg.LogIngest,
		diskFree: logIngestDiskFree,
		statFile: os.Stat,
		remove:   os.Remove,
		rename:   os.Rename,
		openWrite: func(path string, flag int, mode os.FileMode) (logIngestWritableFile, error) {
			return os.OpenFile(path, flag, mode)
		},
	}
}

// StageUpload consumes r completely and records the file size before any active log is modified.
func (s *LogIngestService) StageUpload(ctx context.Context, r io.Reader) (*StagedLogUpload, error) {
	if s == nil || r == nil || s.cfg.MaxUploadBytes <= 0 {
		return nil, ErrLogIngestStorageUnavailable
	}
	maxAccepted := s.cfg.MaxUploadBytes
	if s.cfg.MaxFileBytes > 0 && s.cfg.MaxFileBytes < maxAccepted {
		maxAccepted = s.cfg.MaxFileBytes
	}
	if err := os.MkdirAll(s.cfg.Dir, 0o750); err != nil {
		return nil, fmt.Errorf("%w: create log directory: %v", ErrLogIngestStorageUnavailable, err)
	}
	tmp, err := os.CreateTemp(s.cfg.Dir, ".log-ingest-*")
	if err != nil {
		return nil, fmt.Errorf("%w: create staging file: %v", ErrLogIngestStorageUnavailable, err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	written, err := copyWithContext(ctx, tmp, io.LimitReader(r, maxAccepted+1))
	if err != nil {
		cleanup()
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return nil, ErrLogIngestTooLarge
		}
		return nil, fmt.Errorf("%w: stage upload: %v", ErrLogIngestStorageUnavailable, err)
	}
	if written > maxAccepted {
		cleanup()
		return nil, ErrLogIngestTooLarge
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("%w: close staging file: %v", ErrLogIngestStorageUnavailable, err)
	}
	return &StagedLogUpload{path: tmpPath, size: written}, nil
}

// CommitUpload appends the staged file exactly as received and syncs the active file.
func (s *LogIngestService) CommitUpload(ctx context.Context, upload *StagedLogUpload) (int64, error) {
	if s == nil || upload == nil || upload.path == "" {
		return 0, ErrLogIngestStorageUnavailable
	}
	if upload.size == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(s.cfg.Dir, 0o750); err != nil {
		return 0, fmt.Errorf("%w: create log directory: %v", ErrLogIngestStorageUnavailable, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	activePath := filepath.Join(s.cfg.Dir, s.cfg.ActiveFile)
	if err := s.checkFreeSpace(); err != nil {
		return 0, err
	}
	if err := s.rotateIfNeeded(activePath, upload.size); err != nil {
		return 0, err
	}

	_, statErr := s.statFile(activePath)
	created := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !created {
		return 0, fmt.Errorf("%w: inspect active log: %v", ErrLogIngestStorageUnavailable, statErr)
	}
	active, err := s.openWrite(activePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return 0, fmt.Errorf("%w: open active log: %v", ErrLogIngestStorageUnavailable, err)
	}
	defer func() { _ = active.Close() }()
	if created {
		_ = active.Chmod(0o640)
	}

	staged, err := os.Open(upload.path)
	if err != nil {
		return 0, fmt.Errorf("%w: open staged upload: %v", ErrLogIngestStorageUnavailable, err)
	}
	defer func() { _ = staged.Close() }()

	written, err := copyWithContext(ctx, active, staged)
	if err != nil {
		return written, fmt.Errorf("%w: append active log: %v", ErrLogIngestStorageUnavailable, err)
	}
	if err := active.Sync(); err != nil {
		_ = active.Close()
		return written, fmt.Errorf("%w: sync active log: %v", ErrLogIngestStorageUnavailable, err)
	}
	if err := active.Close(); err != nil {
		return written, fmt.Errorf("%w: close active log: %v", ErrLogIngestStorageUnavailable, err)
	}
	return written, nil
}

// Cleanup removes the staging file. It is safe to call more than once.
func (u *StagedLogUpload) Cleanup() error {
	if u == nil || u.path == "" {
		return nil
	}
	path := u.path
	u.path = ""
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *LogIngestService) checkFreeSpace() error {
	if s.cfg.MinFreeBytes <= 0 {
		return nil
	}
	free, err := s.diskFree(s.cfg.Dir)
	if err != nil {
		return fmt.Errorf("%w: inspect free space: %v", ErrLogIngestStorageUnavailable, err)
	}
	if free < uint64(s.cfg.MinFreeBytes) {
		return ErrLogIngestInsufficientStorage
	}
	return nil
}

func (s *LogIngestService) rotateIfNeeded(activePath string, incoming int64) error {
	info, err := s.statFile(activePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: inspect active log: %v", ErrLogIngestStorageUnavailable, err)
	}
	if info.Size() == 0 || info.Size()+incoming <= s.cfg.MaxFileBytes {
		return nil
	}

	backupPath := filepath.Join(s.cfg.Dir, s.cfg.BackupFile)
	if err := s.remove(backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove previous backup: %v", ErrLogIngestStorageUnavailable, err)
	}
	if err := s.rename(activePath, backupPath); err != nil {
		return fmt.Errorf("%w: rotate active log: %v", ErrLogIngestStorageUnavailable, err)
	}
	return nil
}

func logIngestDiskFree(path string) (uint64, error) {
	usage, err := disk.Usage(path)
	if err != nil {
		return 0, err
	}
	return usage.Free, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	buffer := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		read, readErr := src.Read(buffer)
		if read > 0 {
			written, writeErr := dst.Write(buffer[:read])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
			if written != read {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}
