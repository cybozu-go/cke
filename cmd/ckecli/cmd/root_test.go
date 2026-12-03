package cmd

import (
	"os"
	"testing"
)

func TestEnvOrDefault(t *testing.T) {
	tests := []struct {
		name  string
		value string
		set   bool
		want  string
	}{
		{name: "unset", want: "/etc/cke/config.yml"},
		{name: "empty", value: "", set: true, want: "/etc/cke/config.yml"},
		{name: "set", value: "/etc/cke/config-ro.yml", set: true, want: "/etc/cke/config-ro.yml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CKECLI_TEST_CONFIG", tt.value)
			if !tt.set {
				os.Unsetenv("CKECLI_TEST_CONFIG")
			}
			if got := envOrDefault("CKECLI_TEST_CONFIG", "/etc/cke/config.yml"); got != tt.want {
				t.Errorf("envOrDefault() = %q, want %q", got, tt.want)
			}
		})
	}
}
