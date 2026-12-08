package logger

import (
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestResolveLogFilePath_Default(t *testing.T) {
	got := resolveLogFilePath("")
	if got != DefaultLogPath {
		t.Fatalf("resolveLogFilePath() = %q, want %q", got, DefaultLogPath)
	}
}

func TestResolveLogFilePath_ExplicitPath(t *testing.T) {
	got := resolveLogFilePath("/var/log/custom.log")
	if got != "/var/log/custom.log" {
		t.Fatalf("resolveLogFilePath() = %q, want explicit path", got)
	}
}

func TestNormalizedOptions_InvalidFallback(t *testing.T) {
	opts := InitOptions{
		Level:           "TRACE",
		Format:          "TEXT",
		ServiceName:     "",
		Environment:     "",
		StacktraceLevel: "panic",
		Output: OutputOptions{
			ToStdout: false,
			ToFile:   false,
		},
		Rotation: RotationOptions{
			MaxSizeMB:  0,
			MaxBackups: -1,
			MaxAgeDays: -1,
		},
		Sampling: SamplingOptions{
			Enabled:    true,
			Initial:    0,
			Thereafter: 0,
		},
	}
	out := opts.normalized()
	if out.Level != "trace" {
		// normalized 仅做 trim/lower，不做校验；校验在 config 层。
		t.Fatalf("normalized level should preserve value for upstream validation, got %q", out.Level)
	}
	if !out.Output.ToStdout {
		t.Fatalf("normalized output should fallback to stdout")
	}
	if out.Output.FilePath != DefaultLogPath {
		t.Fatalf("normalized file path = %q", out.Output.FilePath)
	}
	if out.Output.DirectoryMode != DefaultLogDirectoryMode {
		t.Fatalf("normalized directory mode = %#o", out.Output.DirectoryMode)
	}
	if out.Output.FileMode != DefaultLogFileMode {
		t.Fatalf("normalized file mode = %#o", out.Output.FileMode)
	}
	if out.Rotation.MaxSizeMB != 100 {
		t.Fatalf("normalized max_size_mb = %d", out.Rotation.MaxSizeMB)
	}
	if out.Rotation.MaxBackups != 10 {
		t.Fatalf("normalized max_backups = %d", out.Rotation.MaxBackups)
	}
	if out.Rotation.MaxAgeDays != 7 {
		t.Fatalf("normalized max_age_days = %d", out.Rotation.MaxAgeDays)
	}
	if out.Sampling.Initial != 100 || out.Sampling.Thereafter != 100 {
		t.Fatalf("normalized sampling defaults invalid: %+v", out.Sampling)
	}
}

func TestParseLogFileMode(t *testing.T) {
	tests := []struct {
		raw      string
		fallback os.FileMode
		want     os.FileMode
	}{
		{raw: "0750", fallback: 0o700, want: 0o750},
		{raw: "0o640", fallback: 0o600, want: 0o640},
		{raw: "2750", fallback: 0o700, want: 0o2750},
		{raw: "not-a-mode", fallback: 0o700, want: 0o700},
		{raw: "9999", fallback: 0o600, want: 0o600},
	}
	for _, test := range tests {
		if got := parseLogFileMode(test.raw, test.fallback); got != test.want {
			t.Fatalf("parseLogFileMode(%q) = %#o, want %#o", test.raw, got, test.want)
		}
	}
}

func TestBuildFileCore_InvalidPathFallback(t *testing.T) {
	opts := bootstrapOptions()
	opts.Output.ToFile = true
	opts.Output.FilePath = filepath.Join(os.DevNull, "logs", "sub2api.log")
	encoderCfg := zapcore.EncoderConfig{
		TimeKey:     "time",
		LevelKey:    "level",
		MessageKey:  "msg",
		EncodeTime:  zapcore.ISO8601TimeEncoder,
		EncodeLevel: zapcore.CapitalLevelEncoder,
	}
	encoder := zapcore.NewJSONEncoder(encoderCfg)
	_, _, err := buildFileCore(encoder, zap.NewAtomicLevel(), opts)
	if err == nil {
		t.Fatalf("buildFileCore() expected error for invalid path")
	}
}
