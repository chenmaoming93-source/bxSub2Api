package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	SecurityExtractorStatusSuccess = "success"
	SecurityExtractorStatusEmpty   = "empty"
	SecurityExtractorStatusError   = "error"
	SecurityExtractorStatusTimeout = "timeout"

	securityExtractorDefaultTimeoutMS = 300
	securityExtractorMaxTimeoutMS     = 2000
	securityExtractorMaxStderrBytes   = 16 * 1024
	securityExtractorMaxBodyArgBytes  = 64 * 1024
	securityExtractorWindowsBodyBytes = 24 * 1024
)

var (
	ErrSecurityExtractorTimeout      = errors.New("security extractor timed out")
	ErrSecurityExtractorOutputLimit  = errors.New("security extractor output exceeds limit")
	ErrSecurityExtractorInvalidJSON  = errors.New("security extractor output is not valid JSON")
	ErrSecurityExtractorEmptyOutput  = errors.New("security extractor output is empty")
	ErrSecurityExtractorTextTooLarge = errors.New("security extractor text exceeds SingGuard limit")
)

// SecurityCheckExtractorInput carries request values used by argument placeholders.
type SecurityCheckExtractorInput struct {
	Body      []byte
	Protocol  string
	GroupID   int64
	Model     string
	RequestID string
}

// SecurityCheckExtractorOutput is the successful extracted text plus diagnostic metadata.
type SecurityCheckExtractorOutput struct {
	Text         string
	Stderr       string
	Latency      time.Duration
	ExitCode     int
	OutputBytes  int
	ArgumentList []string
}

// SecurityCheckExtractorService loads a configured script and executes it as a constrained subprocess.
type SecurityCheckExtractorService struct {
	scripts        *SecurityCheckExtractorScriptService
	pythonPath     string
	maxInputBytes  int64
	maxOutputBytes int64
	concurrency    chan struct{}
}

func NewSecurityCheckExtractorService(scripts *SecurityCheckExtractorScriptService, cfg config.SingGuardExtractorConfig) *SecurityCheckExtractorService {
	pythonPath := strings.TrimSpace(cfg.PythonPath)
	if pythonPath == "" {
		pythonPath = "python3"
	}
	maxInputBytes := cfg.MaxInputBytes
	if maxInputBytes <= 0 {
		maxInputBytes = 4 * 1024 * 1024
	}
	maxOutputBytes := cfg.MaxOutputBytes
	if maxOutputBytes <= 0 {
		maxOutputBytes = 256 * 1024
	}
	maxConcurrency := cfg.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = 8
	}
	return &SecurityCheckExtractorService{
		scripts:        scripts,
		pythonPath:     pythonPath,
		maxInputBytes:  maxInputBytes,
		maxOutputBytes: maxOutputBytes,
		concurrency:    make(chan struct{}, maxConcurrency),
	}
}

func (s *SecurityCheckExtractorService) Extract(ctx context.Context, cfg domain.SecurityCheckExtractorConfig, input SecurityCheckExtractorInput) (SecurityCheckExtractorOutput, error) {
	var result SecurityCheckExtractorOutput
	if s == nil || s.scripts == nil {
		return result, errors.New("security extractor is not configured")
	}
	if !cfg.Enabled {
		return result, nil
	}
	metadata, err := s.scripts.Get(ctx, cfg.ScriptID)
	if err != nil {
		return result, err
	}
	if !strings.EqualFold(metadata.SHA256, strings.TrimSpace(cfg.ScriptSHA256)) {
		return result, errors.New("security extractor script hash does not match configuration")
	}
	if int64(len(input.Body)) > s.maxInputBytes {
		return result, fmt.Errorf("security extractor input exceeds %d bytes", s.maxInputBytes)
	}
	if bytes.IndexByte(input.Body, 0) >= 0 {
		return result, errors.New("security extractor input contains NUL")
	}
	if argumentsContainPlaceholder(metadata.Arguments, "%{body}") {
		maxBodyArgumentBytes := securityExtractorMaxBodyArgBytes
		if runtime.GOOS == "windows" {
			maxBodyArgumentBytes = securityExtractorWindowsBodyBytes
		}
		if len(input.Body) > maxBodyArgumentBytes {
			return result, fmt.Errorf("security extractor body argument exceeds %d bytes", maxBodyArgumentBytes)
		}
	}

	timeoutMS := cfg.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = securityExtractorDefaultTimeoutMS
	}
	if timeoutMS > securityExtractorMaxTimeoutMS {
		timeoutMS = securityExtractorMaxTimeoutMS
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
	defer cancel()

	scriptPath, err := s.scripts.ScriptPath(metadata.ScriptID)
	if err != nil {
		return result, err
	}
	bodyFile, cleanup, err := s.createBodyFile(input.Body, metadata.Arguments)
	if err != nil {
		return result, err
	}
	defer cleanup()
	arguments, err := expandSecurityExtractorArguments(metadata.Arguments, securityExtractorValues{
		scriptPath: scriptPath,
		body:       string(input.Body),
		bodyFile:   bodyFile,
		protocol:   input.Protocol,
		groupID:    input.GroupID,
		model:      input.Model,
		requestID:  input.RequestID,
	})
	if err != nil {
		return result, err
	}
	result.ArgumentList = append([]string(nil), arguments...)

	select {
	case s.concurrency <- struct{}{}:
		defer func() { <-s.concurrency }()
	case <-runCtx.Done():
		return result, extractorContextError(runCtx)
	}

	stdout := newLimitedBuffer(s.maxOutputBytes)
	stderr := newLimitedBuffer(securityExtractorMaxStderrBytes)
	cmd := exec.CommandContext(runCtx, s.pythonPath, arguments...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = securityExtractorEnvironment()
	cmd.Dir = s.scripts.TempDirectory()
	started := time.Now()
	runErr := cmd.Run()
	result.Latency = time.Since(started)
	result.Stderr = stderr.String()
	result.OutputBytes = stdout.Len()
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}

	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return result, ErrSecurityExtractorTimeout
	}
	if stdout.Overflowed() {
		return result, ErrSecurityExtractorOutputLimit
	}
	if runErr != nil {
		if result.Stderr != "" {
			return result, fmt.Errorf("security extractor exited with code %d: %w: %s", result.ExitCode, runErr, result.Stderr)
		}
		return result, fmt.Errorf("security extractor exited with code %d: %w", result.ExitCode, runErr)
	}

	text, err := parseSecurityExtractorOutput(metadata.OutputFormat, stdout.Bytes())
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(text) == "" {
		return result, nil
	}
	if len([]rune(text)) > SingGuardMaxTextChars {
		return result, ErrSecurityExtractorTextTooLarge
	}
	result.Text = text
	return result, nil
}

func (s *SecurityCheckExtractorService) Status(result SecurityCheckExtractorOutput, err error) string {
	switch {
	case errors.Is(err, ErrSecurityExtractorTimeout) || errors.Is(err, context.DeadlineExceeded):
		return SecurityExtractorStatusTimeout
	case err != nil:
		return SecurityExtractorStatusError
	case strings.TrimSpace(result.Text) == "":
		return SecurityExtractorStatusEmpty
	default:
		return SecurityExtractorStatusSuccess
	}
}

type securityExtractorValues struct {
	scriptPath string
	body       string
	bodyFile   string
	protocol   string
	groupID    int64
	model      string
	requestID  string
}

func expandSecurityExtractorArguments(templates []string, values securityExtractorValues) ([]string, error) {
	arguments := make([]string, len(templates))
	replacements := map[string]string{
		"%{script_path}": values.scriptPath,
		"%{body}":        values.body,
		"%{body_file}":   values.bodyFile,
		"%{protocol}":    values.protocol,
		"%{group_id}":    fmt.Sprintf("%d", values.groupID),
		"%{model}":       values.model,
		"%{request_id}":  values.requestID,
	}
	for index, template := range templates {
		expanded := template
		for placeholder, value := range replacements {
			expanded = strings.ReplaceAll(expanded, placeholder, value)
		}
		if strings.ContainsRune(expanded, '\x00') {
			return nil, fmt.Errorf("security extractor argument %d contains NUL after expansion", index)
		}
		maxArgumentBytes := 96 * 1024
		if runtime.GOOS == "windows" {
			maxArgumentBytes = securityExtractorWindowsBodyBytes
		}
		if len(expanded) > maxArgumentBytes {
			return nil, fmt.Errorf("security extractor argument %d exceeds %d bytes after expansion", index, maxArgumentBytes)
		}
		arguments[index] = expanded
	}
	return arguments, nil
}

func argumentsContainPlaceholder(arguments []string, placeholder string) bool {
	for _, argument := range arguments {
		if strings.Contains(argument, placeholder) {
			return true
		}
	}
	return false
}

func (s *SecurityCheckExtractorService) createBodyFile(body []byte, arguments []string) (string, func(), error) {
	noop := func() {}
	if s == nil || s.scripts == nil || !argumentsContainPlaceholder(arguments, "%{body_file}") {
		return "", noop, nil
	}
	file, err := os.CreateTemp(s.scripts.TempDirectory(), ".request-*.json")
	if err != nil {
		return "", noop, fmt.Errorf("create security extractor request file: %w", err)
	}
	path := file.Name()
	cleanup := func() { _ = os.Remove(path) }
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		cleanup()
		return "", noop, err
	}
	if _, err := file.Write(body); err != nil {
		_ = file.Close()
		cleanup()
		return "", noop, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", noop, err
	}
	return path, cleanup, nil
}

func parseSecurityExtractorOutput(format string, raw []byte) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", nil
	}
	switch format {
	case SecurityExtractorOutputText:
		return strings.TrimSpace(string(raw)), nil
	case SecurityExtractorOutputJSONString:
		var payload struct {
			Text string `json:"text"`
		}
		if err := decodeSingleJSON(raw, &payload); err != nil {
			return "", fmt.Errorf("%w: %v", ErrSecurityExtractorInvalidJSON, err)
		}
		return strings.TrimSpace(payload.Text), nil
	case SecurityExtractorOutputJSONArray:
		var turns []string
		if err := decodeSingleJSON(raw, &turns); err != nil {
			return "", fmt.Errorf("%w: %v", ErrSecurityExtractorInvalidJSON, err)
		}
		for index, turn := range turns {
			if strings.TrimSpace(turn) == "" {
				return "", fmt.Errorf("%w: item %d is empty", ErrSecurityExtractorInvalidJSON, index)
			}
		}
		return strings.Join(turns, "\n----\n"), nil
	default:
		return "", fmt.Errorf("unsupported security extractor output format %q", format)
	}
}

func decodeSingleJSON(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("stdout contains multiple JSON values")
		}
		return err
	}
	return nil
}

func securityExtractorEnvironment() []string {
	keys := []string{
		"PATH",
		"SystemRoot",
		"WINDIR",
		"TEMP",
		"TMP",
		"TMPDIR",
	}
	env := make([]string, 0, len(keys)+5)
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			env = append(env, key+"="+value)
		}
	}
	env = append(env,
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"PYTHONIOENCODING=utf-8",
		"PYTHONUTF8=1",
	)
	if runtime.GOOS == "linux" {
		env = append(env, "TZ=Asia/Shanghai")
	}
	return env
}

func extractorContextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrSecurityExtractorTimeout
	}
	return ctx.Err()
}

type limitedBuffer struct {
	bytes.Buffer
	limit      int64
	overflowed bool
}

func newLimitedBuffer(limit int64) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	remaining := b.limit - int64(b.Len())
	if remaining <= 0 {
		b.overflowed = true
		return len(p), nil
	}
	if int64(len(p)) > remaining {
		_, _ = b.Buffer.Write(p[:remaining])
		b.overflowed = true
		return len(p), nil
	}
	_, _ = b.Buffer.Write(p)
	return len(p), nil
}

func (b *limitedBuffer) Overflowed() bool {
	return b.overflowed
}
