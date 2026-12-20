package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zidane0000/ai-interview-platform/config"
)

func TestLoadConfig(t *testing.T) {
	testCases := []struct {
		name        string
		dbURL       string
		port        string
		expectError bool
		expectPort  string
	}{
		{
			name:        "default port",
			dbURL:       "postgres://user:pass@localhost:5432/db",
			port:        "",
			expectError: false,
			expectPort:  "8080",
		},
		{
			name:        "custom port",
			dbURL:       "postgres://user:pass@localhost:5432/db",
			port:        "1234",
			expectError: false,
			expectPort:  "1234",
		}, {
			name:        "missing db url (uses memory backend)",
			dbURL:       "",
			port:        "",
			expectError: false,
			expectPort:  "8080",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			os.Setenv("DATABASE_URL", tc.dbURL)
			os.Setenv("PORT", tc.port)

			cfg, err := config.LoadConfig()
			if tc.expectError {
				if err == nil {
					t.Errorf("expected error but got nil")
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if cfg.Port != tc.expectPort {
					t.Errorf("expected port %s, got %s", tc.expectPort, cfg.Port)
				}
			}
		})
	}
}

func TestLoadConfigAI(t *testing.T) {
	aiVars := []string{"AI_PROVIDER", "AI_MODEL", "OPENAI_API_KEY", "OPENAI_BASE_URL", "GEMINI_API_KEY", "AI_REQUEST_TIMEOUT", "AI_ALLOW_CLIENT_KEYS", "AI_ALLOW_CLIENT_BASE_URL"}

	testCases := []struct {
		name          string
		env           map[string]string
		expectError   string
		expectServer  bool
		expectBaseURL string
	}{
		{name: "nothing set: no server model", env: map[string]string{}},
		{name: "mock provider", env: map[string]string{"AI_PROVIDER": "mock"}},
		{name: "openai with key", env: map[string]string{"AI_PROVIDER": "openai", "AI_MODEL": "gpt-4o-mini", "OPENAI_API_KEY": "sk-x"}, expectServer: true},
		{
			name:          "keyless ollama, trailing slash trimmed",
			env:           map[string]string{"AI_PROVIDER": "OpenAI", "AI_MODEL": "llama3.1", "OPENAI_BASE_URL": "http://localhost:11434/v1/"},
			expectServer:  true,
			expectBaseURL: "http://localhost:11434/v1",
		},
		{name: "openai without key or base URL", env: map[string]string{"AI_PROVIDER": "openai", "AI_MODEL": "m"}, expectError: "OPENAI_API_KEY"},
		{name: "openai without model", env: map[string]string{"AI_PROVIDER": "openai", "OPENAI_API_KEY": "sk-x"}, expectError: "AI_MODEL"},
		{name: "bad base URL", env: map[string]string{"AI_PROVIDER": "openai", "AI_MODEL": "m", "OPENAI_BASE_URL": "localhost:11434"}, expectError: "OPENAI_BASE_URL"},
		{name: "gemini without key", env: map[string]string{"AI_PROVIDER": "gemini", "AI_MODEL": "m"}, expectError: "GEMINI_API_KEY"},
		{name: "unknown provider", env: map[string]string{"AI_PROVIDER": "anthropic"}, expectError: "invalid AI_PROVIDER"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range aiVars {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			cfg, err := config.LoadConfig()
			if tc.expectError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.expectError) {
					t.Fatalf("expected error containing %q, got %v", tc.expectError, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.ServerAIEnabled() != tc.expectServer {
				t.Errorf("ServerAIEnabled = %v, want %v", cfg.ServerAIEnabled(), tc.expectServer)
			}
			if tc.expectBaseURL != "" && cfg.OpenAIBaseURL != tc.expectBaseURL {
				t.Errorf("OpenAIBaseURL = %q, want %q", cfg.OpenAIBaseURL, tc.expectBaseURL)
			}
			if !cfg.AllowClientKeys || cfg.AllowClientBaseURL {
				t.Errorf("unexpected BYOK defaults: AllowClientKeys=%v AllowClientBaseURL=%v", cfg.AllowClientKeys, cfg.AllowClientBaseURL)
			}
		})
	}
}

func TestLoadConfigAIFlags(t *testing.T) {
	testCases := []struct {
		name          string
		env           map[string]string
		expectError   string
		expectKeys    bool
		expectBaseURL bool
		expectTimeout time.Duration
	}{
		{name: "defaults", env: map[string]string{}, expectKeys: true, expectBaseURL: false, expectTimeout: 60 * time.Second},
		{name: "explicit values", env: map[string]string{"AI_ALLOW_CLIENT_KEYS": "false", "AI_ALLOW_CLIENT_BASE_URL": "true", "AI_REQUEST_TIMEOUT": "5m"}, expectKeys: false, expectBaseURL: true, expectTimeout: 5 * time.Minute},
		{name: "invalid bool is an error, not the default", env: map[string]string{"AI_ALLOW_CLIENT_KEYS": "no"}, expectError: "AI_ALLOW_CLIENT_KEYS"},
		{name: "invalid base URL flag", env: map[string]string{"AI_ALLOW_CLIENT_BASE_URL": "yes"}, expectError: "AI_ALLOW_CLIENT_BASE_URL"},
		{name: "duration without unit", env: map[string]string{"AI_REQUEST_TIMEOUT": "120"}, expectError: "AI_REQUEST_TIMEOUT"},
		{name: "non-positive duration", env: map[string]string{"AI_REQUEST_TIMEOUT": "0s"}, expectError: "AI_REQUEST_TIMEOUT"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"AI_PROVIDER", "AI_ALLOW_CLIENT_KEYS", "AI_ALLOW_CLIENT_BASE_URL", "AI_REQUEST_TIMEOUT"} {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			cfg, err := config.LoadConfig()
			if tc.expectError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.expectError) {
					t.Fatalf("expected error containing %q, got %v", tc.expectError, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.AllowClientKeys != tc.expectKeys || cfg.AllowClientBaseURL != tc.expectBaseURL || cfg.AIRequestTimeout != tc.expectTimeout {
				t.Errorf("got keys=%v baseURL=%v timeout=%v", cfg.AllowClientKeys, cfg.AllowClientBaseURL, cfg.AIRequestTimeout)
			}
		})
	}
}
