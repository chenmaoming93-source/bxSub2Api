package config

import "testing"

func TestValidateSingGuardExtractorConfig(t *testing.T) {
	valid := SingGuardExtractorConfig{
		Directory:      "/app/data/security-extractors",
		PythonPath:     "python3",
		MaxUploadBytes: 256 * 1024,
		MaxInputBytes:  4 * 1024 * 1024,
		MaxOutputBytes: 256 * 1024,
		MaxConcurrency: 8,
	}
	if err := validateSingGuardExtractorConfig(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if err := validateSingGuardExtractorConfig(SingGuardExtractorConfig{}); err != nil {
		t.Fatalf("zero config should remain backward compatible: %v", err)
	}
	invalid := valid
	invalid.MaxConcurrency = 0
	if err := validateSingGuardExtractorConfig(invalid); err == nil {
		t.Fatal("expected invalid concurrency error")
	}
	invalid = valid
	invalid.PythonPath = ""
	if err := validateSingGuardExtractorConfig(invalid); err == nil {
		t.Fatal("expected missing python path error")
	}
}
