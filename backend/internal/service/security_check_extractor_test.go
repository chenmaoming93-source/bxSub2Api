package service

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
)

func TestSecurityCheckExtractorScriptServiceLifecycle(t *testing.T) {
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		MaxUploadBytes: 4096,
	}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new script service: %v", err)
	}
	metadata, err := scripts.Upload(context.Background(), strings.NewReader("print('ok')\n"), "example.py", []string{"%{script_path}", "%{body_file}"}, SecurityExtractorOutputText)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if metadata.SHA256 == "" || metadata.ScriptID == "" {
		t.Fatalf("unexpected metadata: %#v", metadata)
	}
	loaded, err := scripts.Get(context.Background(), metadata.ScriptID)
	if err != nil || loaded.OriginalFilename != "example.py" {
		t.Fatalf("get metadata=%#v err=%v", loaded, err)
	}
	items, err := scripts.List(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("list items=%#v err=%v", items, err)
	}
	if err := scripts.ValidateReference(context.Background(), domain.SecurityCheckExtractorConfig{
		Enabled:      true,
		ScriptID:     metadata.ScriptID,
		ScriptSHA256: metadata.SHA256,
		TimeoutMS:    300,
	}); err != nil {
		t.Fatalf("validate reference: %v", err)
	}
	if err := scripts.Delete(context.Background(), metadata.ScriptID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := scripts.Get(context.Background(), metadata.ScriptID); err == nil {
		t.Fatal("expected deleted script to be missing")
	}
}

func TestValidateSecurityExtractorArgumentsRejectsUnknownPlaceholder(t *testing.T) {
	if _, err := ValidateSecurityExtractorArguments([]string{"%{script_path}", "%{unknown}"}); err == nil {
		t.Fatal("expected unknown placeholder error")
	}
	if _, err := ValidateSecurityExtractorArguments([]string{"--fixed"}); err == nil {
		t.Fatal("expected missing script path error")
	}
}

func TestSecurityCheckExtractorScriptServiceDetectsTamperedFile(t *testing.T) {
	cfg := config.SingGuardExtractorConfig{Directory: t.TempDir(), MaxUploadBytes: 4096}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new script service: %v", err)
	}
	metadata, err := scripts.Upload(context.Background(), strings.NewReader("print('original')"), "script.py", []string{"%{script_path}"}, SecurityExtractorOutputText)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	scriptPath := filepath.Join(scripts.Directory(), metadata.ScriptID+".py")
	if err := os.Chmod(scriptPath, 0o600); err != nil {
		t.Fatalf("make script writable: %v", err)
	}
	if err := os.WriteFile(scriptPath, []byte("print('tampered')"), 0o600); err != nil {
		t.Fatalf("tamper script: %v", err)
	}
	if _, err := scripts.Get(context.Background(), metadata.ScriptID); err == nil {
		t.Fatal("expected tampered script hash rejection")
	}
	if err := scripts.Delete(context.Background(), metadata.ScriptID); err != nil {
		t.Fatalf("tampered script should remain deletable: %v", err)
	}
}

func TestSecurityCheckExtractorScriptServiceRejectsInvalidUploads(t *testing.T) {
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		MaxUploadBytes: 8,
	}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new script service: %v", err)
	}
	tests := []struct {
		name       string
		file       string
		body       string
		arguments  []string
		outputMode string
	}{
		{name: "extension", file: "script.txt", body: "print(1)", arguments: []string{"%{script_path}"}, outputMode: SecurityExtractorOutputText},
		{name: "too large", file: "script.py", body: "print('too large')", arguments: []string{"%{script_path}"}, outputMode: SecurityExtractorOutputText},
		{name: "output mode", file: "script.py", body: "print(1)", arguments: []string{"%{script_path}"}, outputMode: "yaml"},
		{name: "placeholder", file: "script.py", body: "print(1)", arguments: []string{"%{script_path}", "%{secret}"}, outputMode: SecurityExtractorOutputText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := scripts.Upload(context.Background(), strings.NewReader(tt.body), tt.file, tt.arguments, tt.outputMode); err == nil {
				t.Fatal("expected upload rejection")
			}
		})
	}
}

func TestSecurityCheckExtractorReadsStdoutInConfiguredFormats(t *testing.T) {
	pythonPath := securityExtractorTestPythonPath(t)
	tests := []struct {
		name         string
		script       string
		outputFormat string
		want         string
	}{
		{
			name:         "json array",
			script:       `import json; print(json.dumps(["first", "second"], ensure_ascii=False))`,
			outputFormat: SecurityExtractorOutputJSONArray,
			want:         "first\n----\nsecond",
		},
		{
			name:         "json string",
			script:       `import json; print(json.dumps({"text": "single"}, ensure_ascii=False))`,
			outputFormat: SecurityExtractorOutputJSONString,
			want:         "single",
		},
		{
			name:         "text",
			script:       `print("plain text")`,
			outputFormat: SecurityExtractorOutputText,
			want:         "plain text",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			extractor, cfg := newSecurityExtractorTestService(t, pythonPath, tt.script, tt.outputFormat)
			output, err := extractor.Extract(context.Background(), cfg, SecurityCheckExtractorInput{
				Body:     []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
				Protocol: "openai_chat",
				GroupID:  12,
				Model:    "test-model",
			})
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if output.Text != tt.want {
				t.Fatalf("text=%q want=%q", output.Text, tt.want)
			}
		})
	}
}

func TestSecurityCheckExtractorPassesBodyAndOtherArguments(t *testing.T) {
	pythonPath := securityExtractorTestPythonPath(t)
	script := `import json,sys
body = json.loads(sys.argv[1])
print(json.dumps({
  "text": body["messages"][0]["content"] + "|" + sys.argv[2] + "|" + sys.argv[3]
}, ensure_ascii=False))`
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		PythonPath:     pythonPath,
		MaxUploadBytes: 8192,
		MaxInputBytes:  1024 * 1024,
		MaxOutputBytes: 8192,
		MaxConcurrency: 2,
	}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new scripts: %v", err)
	}
	metadata, err := scripts.Upload(context.Background(), strings.NewReader(script), "custom.py", []string{
		"%{script_path}", "%{body}", "%{protocol}", "%{model}",
	}, SecurityExtractorOutputJSONString)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	extractor := NewSecurityCheckExtractorService(scripts, cfg)
	output, err := extractor.Extract(context.Background(), domain.SecurityCheckExtractorConfig{
		Enabled: true, ScriptID: metadata.ScriptID, ScriptSHA256: metadata.SHA256, TimeoutMS: 1000,
	}, SecurityCheckExtractorInput{
		Body:     []byte(`{"messages":[{"role":"user","content":"user text"}]}`),
		Protocol: "openai_responses",
		GroupID:  7,
		Model:    "model-x",
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if output.Text != "user text|openai_responses|model-x" {
		t.Fatalf("unexpected text: %q", output.Text)
	}

	if _, err := extractor.Extract(context.Background(), domain.SecurityCheckExtractorConfig{
		Enabled: true, ScriptID: metadata.ScriptID, ScriptSHA256: metadata.SHA256, TimeoutMS: 1000,
	}, SecurityCheckExtractorInput{
		Body:     bytes.Repeat([]byte("x"), securityExtractorMaxBodyArgBytes+1),
		Protocol: "openai_chat",
	}); err == nil {
		t.Fatal("expected oversized body argument rejection")
	}
}

func TestSecurityCheckExtractorPassesLargeBodyThroughBodyFile(t *testing.T) {
	pythonPath := securityExtractorTestPythonPath(t)
	script := `import os,sys
print(os.path.getsize(sys.argv[1]))`
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		PythonPath:     pythonPath,
		MaxUploadBytes: 8192,
		MaxInputBytes:  1024 * 1024,
		MaxOutputBytes: 8192,
		MaxConcurrency: 2,
	}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new scripts: %v", err)
	}
	metadata, err := scripts.Upload(context.Background(), strings.NewReader(script), "large.py", []string{
		"%{script_path}", "%{body_file}",
	}, SecurityExtractorOutputText)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	extractor := NewSecurityCheckExtractorService(scripts, cfg)
	body := bytes.Repeat([]byte("x"), 300*1024)
	output, err := extractor.Extract(context.Background(), domain.SecurityCheckExtractorConfig{
		Enabled: true, ScriptID: metadata.ScriptID, ScriptSHA256: metadata.SHA256, TimeoutMS: 1000,
	}, SecurityCheckExtractorInput{Body: body, Protocol: "openai_chat"})
	if err != nil {
		t.Fatalf("extract large body file: %v", err)
	}
	if output.Text != "307200" {
		t.Fatalf("unexpected body file size: %q", output.Text)
	}
	leftovers, err := filepath.Glob(filepath.Join(scripts.TempDirectory(), ".request-*.json"))
	if err != nil {
		t.Fatalf("glob request temp files: %v", err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("request temp files were not removed: %v", leftovers)
	}
}

func TestSecurityCheckExtractorExpandsAllPlaceholdersWithoutShell(t *testing.T) {
	pythonPath := securityExtractorTestPythonPath(t)
	script := `import sys
print("|".join(sys.argv[1:]))`
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		PythonPath:     pythonPath,
		MaxUploadBytes: 8192,
		MaxInputBytes:  1024 * 1024,
		MaxOutputBytes: 8192,
		MaxConcurrency: 2,
	}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new scripts: %v", err)
	}
	metadata, err := scripts.Upload(context.Background(), strings.NewReader(script), "placeholders.py", []string{
		"%{script_path}", "%{body}", "%{protocol}", "%{group_id}", "%{model}", "%{request_id}",
	}, SecurityExtractorOutputText)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	extractor := NewSecurityCheckExtractorService(scripts, cfg)
	body := "body with spaces; $(echo not-shell) && echo unsafe"
	output, err := extractor.Extract(context.Background(), domain.SecurityCheckExtractorConfig{
		Enabled: true, ScriptID: metadata.ScriptID, ScriptSHA256: metadata.SHA256, TimeoutMS: 1000,
	}, SecurityCheckExtractorInput{
		Body:      []byte(body),
		Protocol:  "anthropic",
		GroupID:   42,
		Model:     "model with spaces",
		RequestID: "req-1",
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	for _, expected := range []string{body, "anthropic", "42", "model with spaces", "req-1"} {
		if !strings.Contains(output.Text, expected) {
			t.Fatalf("expanded output %q missing %q", output.Text, expected)
		}
	}
}

func TestParseSecurityExtractorOutputRejectsMalformedAndExtraStdout(t *testing.T) {
	tests := []struct {
		name   string
		format string
		raw    string
	}{
		{name: "invalid json", format: SecurityExtractorOutputJSONString, raw: "not-json"},
		{name: "extra json", format: SecurityExtractorOutputJSONString, raw: `{"text":"ok"}\n{"text":"extra"}`},
		{name: "empty array item", format: SecurityExtractorOutputJSONArray, raw: `["ok", " "]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseSecurityExtractorOutput(tt.format, []byte(tt.raw)); err == nil {
				t.Fatal("expected output parsing error")
			}
		})
	}
	buffer := newLimitedBuffer(3)
	_, _ = buffer.Write([]byte("abcdef"))
	if !buffer.Overflowed() || buffer.String() != "abc" {
		t.Fatalf("limited buffer overflow=%v value=%q", buffer.Overflowed(), buffer.String())
	}
}

func TestSecurityCheckExtractorReturnsFailuresForFallback(t *testing.T) {
	pythonPath := securityExtractorTestPythonPath(t)
	extractor, cfg := newSecurityExtractorTestService(t, pythonPath, `print("not-json")`, SecurityExtractorOutputJSONString)
	cfg.TimeoutMS = 300
	if _, err := extractor.Extract(context.Background(), cfg, SecurityCheckExtractorInput{Body: []byte(`{}`)}); err == nil {
		t.Fatal("expected invalid output error")
	}

	extractor, cfg = newSecurityExtractorTestService(t, pythonPath, `import time; time.sleep(1)`, SecurityExtractorOutputText)
	cfg.TimeoutMS = 20
	started := time.Now()
	if _, err := extractor.Extract(context.Background(), cfg, SecurityCheckExtractorInput{Body: []byte(`{}`)}); err == nil {
		t.Fatal("expected timeout")
	}
	if elapsed := time.Since(started); elapsed > 900*time.Millisecond {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func newSecurityExtractorTestService(t *testing.T, pythonPath, script, outputFormat string) (*SecurityCheckExtractorService, domain.SecurityCheckExtractorConfig) {
	t.Helper()
	cfg := config.SingGuardExtractorConfig{
		Directory:      t.TempDir(),
		PythonPath:     pythonPath,
		MaxUploadBytes: 16384,
		MaxInputBytes:  1024 * 1024,
		MaxOutputBytes: 16384,
		MaxConcurrency: 2,
	}
	scripts, err := NewSecurityCheckExtractorScriptService(cfg)
	if err != nil {
		t.Fatalf("new scripts: %v", err)
	}
	metadata, err := scripts.Upload(context.Background(), bytes.NewBufferString(script), "test.py", []string{
		"%{script_path}", "--body", "%{body}", "--other", "value",
	}, outputFormat)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	return NewSecurityCheckExtractorService(scripts, cfg), domain.SecurityCheckExtractorConfig{
		Enabled: true, ScriptID: metadata.ScriptID, ScriptSHA256: metadata.SHA256, TimeoutMS: 1000,
	}
}

func securityExtractorTestPythonPath(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{"python3", "python"} {
		if path, err := exec.LookPath(candidate); err == nil {
			if output, err := exec.Command(path, "--version").CombinedOutput(); err == nil && strings.Contains(string(output), "Python ") {
				return path
			}
		}
	}
	t.Skip("python3/python is not available")
	return ""
}
