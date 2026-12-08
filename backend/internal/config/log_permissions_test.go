package config

import "testing"

func TestValidateLogFileMode(t *testing.T) {
	tests := []struct {
		raw     string
		wantErr bool
	}{
		{raw: ""},
		{raw: "0750"},
		{raw: "0o640"},
		{raw: "2750"},
		{raw: "not-a-mode", wantErr: true},
		{raw: "9999", wantErr: true},
		{raw: "0000", wantErr: true},
	}
	for _, test := range tests {
		err := validateLogFileMode("log.output.file_mode", test.raw)
		if test.wantErr && err == nil {
			t.Fatalf("validateLogFileMode(%q) expected error", test.raw)
		}
		if !test.wantErr && err != nil {
			t.Fatalf("validateLogFileMode(%q) error: %v", test.raw, err)
		}
	}
}
