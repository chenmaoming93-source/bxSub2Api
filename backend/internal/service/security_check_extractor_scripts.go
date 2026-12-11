package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	SecurityExtractorOutputText       = "text"
	SecurityExtractorOutputJSONString = "json_string"
	SecurityExtractorOutputJSONArray  = "json_array"

	securityExtractorMetadataVersion = 1
)

var (
	ErrSecurityExtractorScriptNotFound = errors.New("security extractor script not found")
	securityExtractorScriptIDPattern   = regexp.MustCompile(`^extractor-[a-f0-9]{32}$`)
	securityExtractorPlaceholder       = regexp.MustCompile(`%\{[^}]+\}`)
)

var securityExtractorAllowedPlaceholders = map[string]struct{}{
	"%{script_path}": {},
	"%{body}":        {},
	"%{body_file}":   {},
	"%{protocol}":    {},
	"%{group_id}":    {},
	"%{model}":       {},
	"%{request_id}":  {},
}

// SecurityCheckExtractorScriptMetadata is stored beside each immutable script.
type SecurityCheckExtractorScriptMetadata struct {
	SchemaVersion    int       `json:"schema_version"`
	ScriptID         string    `json:"script_id"`
	OriginalFilename string    `json:"original_filename"`
	SHA256           string    `json:"sha256"`
	SizeBytes        int64     `json:"size_bytes"`
	Arguments        []string  `json:"arguments"`
	OutputFormat     string    `json:"output_format"`
	CreatedAt        time.Time `json:"created_at"`
}

// SecurityCheckExtractorScriptService manages scripts in a shared filesystem directory.
type SecurityCheckExtractorScriptService struct {
	directory      string
	maxUploadBytes int64
}

func NewSecurityCheckExtractorScriptService(cfg config.SingGuardExtractorConfig) (*SecurityCheckExtractorScriptService, error) {
	directory := strings.TrimSpace(cfg.Directory)
	if directory == "" {
		directory = "./data/security-extractors"
	}
	absDirectory, err := filepath.Abs(directory)
	if err != nil {
		return nil, fmt.Errorf("resolve security extractor directory: %w", err)
	}
	maxUploadBytes := cfg.MaxUploadBytes
	if maxUploadBytes <= 0 {
		maxUploadBytes = 256 * 1024
	}
	service := &SecurityCheckExtractorScriptService{
		directory:      absDirectory,
		maxUploadBytes: maxUploadBytes,
	}
	if err := service.ensureDirectories(); err != nil {
		return nil, err
	}
	return service, nil
}

func (s *SecurityCheckExtractorScriptService) Directory() string {
	if s == nil {
		return ""
	}
	return s.directory
}

func (s *SecurityCheckExtractorScriptService) TempDirectory() string {
	if s == nil {
		return ""
	}
	return s.tempDirectory()
}

func (s *SecurityCheckExtractorScriptService) ensureDirectories() error {
	if err := os.MkdirAll(s.directory, 0o750); err != nil {
		return fmt.Errorf("create security extractor directory: %w", err)
	}
	if err := os.MkdirAll(s.tempDirectory(), 0o700); err != nil {
		return fmt.Errorf("create security extractor temp directory: %w", err)
	}
	return nil
}

func (s *SecurityCheckExtractorScriptService) tempDirectory() string {
	return filepath.Join(s.directory, ".tmp")
}

// Upload creates one immutable script version and its sidecar metadata.
func (s *SecurityCheckExtractorScriptService) Upload(ctx context.Context, reader io.Reader, originalFilename string, arguments []string, outputFormat string) (SecurityCheckExtractorScriptMetadata, error) {
	var result SecurityCheckExtractorScriptMetadata
	if s == nil {
		return result, errors.New("security extractor script service is not configured")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := s.ensureDirectories(); err != nil {
		return result, err
	}
	originalFilename = filepath.Base(strings.TrimSpace(originalFilename))
	if originalFilename == "" || originalFilename == "." || !strings.EqualFold(filepath.Ext(originalFilename), ".py") {
		return result, errors.New("security extractor script must be a .py file")
	}
	if len(originalFilename) > 160 {
		return result, errors.New("security extractor script filename is too long")
	}
	arguments, err := ValidateSecurityExtractorArguments(arguments)
	if err != nil {
		return result, err
	}
	outputFormat, err = ValidateSecurityExtractorOutputFormat(outputFormat)
	if err != nil {
		return result, err
	}

	scriptID, err := newSecurityExtractorScriptID()
	if err != nil {
		return result, err
	}
	tempFile, err := os.CreateTemp(s.tempDirectory(), ".script-*.tmp")
	if err != nil {
		return result, fmt.Errorf("create extractor script temp file: %w", err)
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if err := tempFile.Chmod(0o600); err != nil {
		_ = tempFile.Close()
		return result, fmt.Errorf("secure extractor script temp file: %w", err)
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tempFile, hash), io.LimitReader(reader, s.maxUploadBytes+1))
	closeErr := tempFile.Close()
	if copyErr != nil {
		return result, fmt.Errorf("write extractor script: %w", copyErr)
	}
	if closeErr != nil {
		return result, fmt.Errorf("close extractor script: %w", closeErr)
	}
	if written == 0 {
		return result, errors.New("security extractor script is empty")
	}
	if written > s.maxUploadBytes {
		return result, fmt.Errorf("security extractor script exceeds %d bytes", s.maxUploadBytes)
	}

	scriptPath := s.scriptPath(scriptID)
	if err := os.Rename(tempPath, scriptPath); err != nil {
		return result, fmt.Errorf("install extractor script: %w", err)
	}
	_ = os.Chmod(scriptPath, 0o440)

	result = SecurityCheckExtractorScriptMetadata{
		SchemaVersion:    securityExtractorMetadataVersion,
		ScriptID:         scriptID,
		OriginalFilename: originalFilename,
		SHA256:           hex.EncodeToString(hash.Sum(nil)),
		SizeBytes:        written,
		Arguments:        append([]string(nil), arguments...),
		OutputFormat:     outputFormat,
		CreatedAt:        time.Now().UTC(),
	}
	if err := s.writeMetadata(result); err != nil {
		_ = os.Remove(scriptPath)
		return SecurityCheckExtractorScriptMetadata{}, err
	}
	return result, nil
}

func (s *SecurityCheckExtractorScriptService) List(ctx context.Context) ([]SecurityCheckExtractorScriptMetadata, error) {
	if s == nil {
		return nil, errors.New("security extractor script service is not configured")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.ensureDirectories(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.directory)
	if err != nil {
		return nil, fmt.Errorf("list security extractor directory: %w", err)
	}
	items := make([]SecurityCheckExtractorScriptMetadata, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		metadata, err := s.readMetadataFile(filepath.Join(s.directory, entry.Name()))
		if err != nil {
			slog.Warn("security_check.extractor_metadata_invalid", "file", entry.Name(), "err", err)
			continue
		}
		if _, err := os.Stat(s.scriptPath(metadata.ScriptID)); err != nil {
			continue
		}
		items = append(items, metadata)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	return items, nil
}

func (s *SecurityCheckExtractorScriptService) Get(ctx context.Context, scriptID string) (SecurityCheckExtractorScriptMetadata, error) {
	if s == nil {
		return SecurityCheckExtractorScriptMetadata{}, errors.New("security extractor script service is not configured")
	}
	if err := ctx.Err(); err != nil {
		return SecurityCheckExtractorScriptMetadata{}, err
	}
	if !securityExtractorScriptIDPattern.MatchString(strings.TrimSpace(scriptID)) {
		return SecurityCheckExtractorScriptMetadata{}, ErrSecurityExtractorScriptNotFound
	}
	metadata, err := s.readMetadataFile(s.metadataPath(scriptID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SecurityCheckExtractorScriptMetadata{}, ErrSecurityExtractorScriptNotFound
		}
		return SecurityCheckExtractorScriptMetadata{}, err
	}
	info, err := os.Stat(s.scriptPath(scriptID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SecurityCheckExtractorScriptMetadata{}, ErrSecurityExtractorScriptNotFound
		}
		return SecurityCheckExtractorScriptMetadata{}, err
	}
	if info.Size() != metadata.SizeBytes {
		return SecurityCheckExtractorScriptMetadata{}, errors.New("security extractor script size does not match metadata")
	}
	data, err := os.ReadFile(s.scriptPath(scriptID))
	if err != nil {
		return SecurityCheckExtractorScriptMetadata{}, fmt.Errorf("read security extractor script: %w", err)
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), metadata.SHA256) {
		return SecurityCheckExtractorScriptMetadata{}, errors.New("security extractor script hash does not match metadata")
	}
	return metadata, nil
}

func (s *SecurityCheckExtractorScriptService) ValidateReference(ctx context.Context, cfg domain.SecurityCheckExtractorConfig) error {
	if !cfg.Enabled {
		return nil
	}
	metadata, err := s.Get(ctx, cfg.ScriptID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(metadata.SHA256, strings.TrimSpace(cfg.ScriptSHA256)) {
		return errors.New("security extractor script hash does not match configuration")
	}
	return nil
}

func (s *SecurityCheckExtractorScriptService) Delete(ctx context.Context, scriptID string) error {
	if s == nil {
		return errors.New("security extractor script service is not configured")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !securityExtractorScriptIDPattern.MatchString(strings.TrimSpace(scriptID)) {
		return ErrSecurityExtractorScriptNotFound
	}
	removed := false
	if err := os.Remove(s.scriptPath(scriptID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete security extractor script: %w", err)
	} else if err == nil {
		removed = true
	}
	if err := os.Remove(s.metadataPath(scriptID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete security extractor metadata: %w", err)
	} else if err == nil {
		removed = true
	}
	if !removed {
		return ErrSecurityExtractorScriptNotFound
	}
	return nil
}

func (s *SecurityCheckExtractorScriptService) ScriptPath(scriptID string) (string, error) {
	if s == nil || !securityExtractorScriptIDPattern.MatchString(scriptID) {
		return "", ErrSecurityExtractorScriptNotFound
	}
	return s.scriptPath(scriptID), nil
}

func (s *SecurityCheckExtractorScriptService) scriptPath(scriptID string) string {
	return filepath.Join(s.directory, scriptID+".py")
}

func (s *SecurityCheckExtractorScriptService) metadataPath(scriptID string) string {
	return filepath.Join(s.directory, scriptID+".meta.json")
}

func (s *SecurityCheckExtractorScriptService) writeMetadata(metadata SecurityCheckExtractorScriptMetadata) error {
	data, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return fmt.Errorf("encode security extractor metadata: %w", err)
	}
	tempFile, err := os.CreateTemp(s.tempDirectory(), ".meta-*.tmp")
	if err != nil {
		return fmt.Errorf("create security extractor metadata temp file: %w", err)
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if err := tempFile.Chmod(0o600); err != nil {
		_ = tempFile.Close()
		return err
	}
	if _, err := tempFile.Write(data); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, s.metadataPath(metadata.ScriptID)); err != nil {
		return fmt.Errorf("install security extractor metadata: %w", err)
	}
	_ = os.Chmod(s.metadataPath(metadata.ScriptID), 0o440)
	return nil
}

func (s *SecurityCheckExtractorScriptService) readMetadataFile(path string) (SecurityCheckExtractorScriptMetadata, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SecurityCheckExtractorScriptMetadata{}, err
	}
	var metadata SecurityCheckExtractorScriptMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return metadata, fmt.Errorf("decode security extractor metadata: %w", err)
	}
	if metadata.SchemaVersion != securityExtractorMetadataVersion || !securityExtractorScriptIDPattern.MatchString(metadata.ScriptID) {
		return metadata, errors.New("security extractor metadata version or script id is invalid")
	}
	if _, err := ValidateSecurityExtractorArguments(metadata.Arguments); err != nil {
		return metadata, err
	}
	if _, err := ValidateSecurityExtractorOutputFormat(metadata.OutputFormat); err != nil {
		return metadata, err
	}
	return metadata, nil
}

func ValidateSecurityExtractorArguments(arguments []string) ([]string, error) {
	if len(arguments) == 0 {
		return nil, errors.New("security extractor arguments must contain %{script_path}")
	}
	if len(arguments) > 32 {
		return nil, errors.New("security extractor arguments cannot exceed 32 items")
	}
	hasScriptPath := false
	result := make([]string, len(arguments))
	for index, argument := range arguments {
		if strings.ContainsRune(argument, '\x00') {
			return nil, fmt.Errorf("security extractor argument %d contains NUL", index)
		}
		if len(argument) > 4096 {
			return nil, fmt.Errorf("security extractor argument %d exceeds 4096 bytes", index)
		}
		for _, token := range securityExtractorPlaceholder.FindAllString(argument, -1) {
			if _, ok := securityExtractorAllowedPlaceholders[token]; !ok {
				return nil, fmt.Errorf("security extractor argument %d contains unsupported placeholder %s", index, token)
			}
			if token == "%{script_path}" {
				hasScriptPath = true
			}
		}
		result[index] = argument
	}
	if !hasScriptPath {
		return nil, errors.New("security extractor arguments must contain %{script_path}")
	}
	return result, nil
}

func ValidateSecurityExtractorOutputFormat(outputFormat string) (string, error) {
	outputFormat = strings.ToLower(strings.TrimSpace(outputFormat))
	switch outputFormat {
	case SecurityExtractorOutputText, SecurityExtractorOutputJSONString, SecurityExtractorOutputJSONArray:
		return outputFormat, nil
	default:
		return "", errors.New("security extractor output_format must be text, json_string or json_array")
	}
}

func newSecurityExtractorScriptID() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate security extractor script id: %w", err)
	}
	return "extractor-" + hex.EncodeToString(random[:]), nil
}
