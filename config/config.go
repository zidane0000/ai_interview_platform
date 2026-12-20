// Configuration loading from environment variables and .env files
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/zidane0000/ai-interview-platform/utils"
)

// Supported values for AI_PROVIDER.
// Kept as plain strings here so the config package does not depend on the ai package.
const (
	AIProviderNone   = ""       // No server-side model; per-request user keys or mock
	AIProviderOpenAI = "openai" // OpenAI or any OpenAI-compatible endpoint (Ollama, vLLM, OpenRouter, Groq, ...)
	AIProviderGemini = "gemini"
	AIProviderMock   = "mock" // Same as AIProviderNone: no server-side model
)

// Config holds all application configuration
type Config struct {
	// Server configuration
	Port            string
	ShutdownTimeout time.Duration

	// Database configuration
	DatabaseURL string

	// Server-side AI configuration (self-host mode).
	// When AIProvider is set, the deployer's own key/model is used for every request
	// and the key never leaves the server.
	AIProvider       string        // AI_PROVIDER: "", "openai", "gemini", "mock"
	AIModel          string        // AI_MODEL: model name sent to the provider
	OpenAIAPIKey     string        // OPENAI_API_KEY: optional when OPENAI_BASE_URL points to a keyless server (e.g. Ollama)
	OpenAIBaseURL    string        // OPENAI_BASE_URL: OpenAI-compatible endpoint, default https://api.openai.com/v1
	GeminiAPIKey     string        // GEMINI_API_KEY
	AIRequestTimeout time.Duration // AI_REQUEST_TIMEOUT: per AI call; local models can be slow

	// Per-request user keys (BYOK) sent by the browser in X-OpenAI-Key / X-Gemini-Key headers.
	AllowClientKeys bool // AI_ALLOW_CLIENT_KEYS (default true)
	// Honor the X-OpenAI-Base-URL header. Off by default: a client-chosen URL lets anyone
	// make the server send requests to arbitrary hosts (SSRF).
	AllowClientBaseURL bool // AI_ALLOW_CLIENT_BASE_URL (default false)
}

// ServerAIEnabled reports whether a server-side model is configured (self-host mode).
func (c *Config) ServerAIEnabled() bool {
	return c.AIProvider == AIProviderOpenAI || c.AIProvider == AIProviderGemini
}

// LoadConfig loads configuration from environment variables
func LoadConfig() (*Config, error) {
	// Load .env file (ignore error if file doesn't exist)
	_ = godotenv.Load()

	cfg := &Config{
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		Port:            utils.GetEnvString("PORT", "8080"),
		ShutdownTimeout: utils.GetEnvDuration("SHUTDOWN_TIMEOUT", 30*time.Second),

		AIProvider:    strings.ToLower(strings.TrimSpace(os.Getenv("AI_PROVIDER"))),
		AIModel:       strings.TrimSpace(os.Getenv("AI_MODEL")),
		OpenAIAPIKey:  os.Getenv("OPENAI_API_KEY"),
		OpenAIBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")), "/"),
		GeminiAPIKey:  os.Getenv("GEMINI_API_KEY"),
	}

	// AI settings are parsed strictly: a typo such as AI_ALLOW_CLIENT_KEYS=no must not
	// silently fall back to the default (which would leave BYOK on).
	var err error
	if cfg.AIRequestTimeout, err = envDuration("AI_REQUEST_TIMEOUT", DefaultAIRequestTimeout); err != nil {
		return nil, err
	}
	if cfg.AllowClientKeys, err = envBool("AI_ALLOW_CLIENT_KEYS", true); err != nil {
		return nil, err
	}
	if cfg.AllowClientBaseURL, err = envBool("AI_ALLOW_CLIENT_BASE_URL", false); err != nil {
		return nil, err
	}

	if err := cfg.validateAI(); err != nil {
		return nil, err
	}

	if cfg.AIProvider == AIProviderNone && (cfg.OpenAIAPIKey != "" || cfg.GeminiAPIKey != "" || cfg.OpenAIBaseURL != "") {
		utils.Warningf("OPENAI_API_KEY, GEMINI_API_KEY or OPENAI_BASE_URL is set but AI_PROVIDER is empty, so they are ignored. Set AI_PROVIDER and AI_MODEL to use a server-side model")
	}

	return cfg, nil
}

// DefaultAIRequestTimeout is the AI_REQUEST_TIMEOUT default
const DefaultAIRequestTimeout = 60 * time.Second

// Defaults returns a Config with the same defaults LoadConfig uses when no variables are set
func Defaults() *Config {
	return &Config{
		Port:             "8080",
		ShutdownTimeout:  30 * time.Second,
		AIRequestTimeout: DefaultAIRequestTimeout,
		AllowClientKeys:  true,
	}
}

// envBool parses a boolean variable; an unset or empty variable returns def
func envBool(name string, def bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false, got %q", name, raw)
	}
	return v, nil
}

// envDuration parses a Go duration variable such as 90s or 2m; an unset or empty variable returns def
func envDuration(name string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration with a unit, such as 90s or 2m, got %q", name, raw)
	}
	return v, nil
}

// validateAI checks the server-side AI settings so misconfiguration fails at startup,
// not on the first interview.
func (c *Config) validateAI() error {
	if c.AIRequestTimeout <= 0 {
		return fmt.Errorf("AI_REQUEST_TIMEOUT must be positive")
	}

	switch c.AIProvider {
	case AIProviderNone, AIProviderMock:
		return nil
	case AIProviderOpenAI:
		if c.OpenAIAPIKey == "" && c.OpenAIBaseURL == "" {
			return fmt.Errorf("AI_PROVIDER=openai requires OPENAI_API_KEY, or OPENAI_BASE_URL for a keyless server such as Ollama")
		}
		if c.OpenAIBaseURL != "" {
			u, err := url.Parse(c.OpenAIBaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("OPENAI_BASE_URL must be an absolute http(s) URL, got %q", c.OpenAIBaseURL)
			}
		}
	case AIProviderGemini:
		if c.GeminiAPIKey == "" {
			return fmt.Errorf("AI_PROVIDER=gemini requires GEMINI_API_KEY")
		}
	default:
		return fmt.Errorf("invalid AI_PROVIDER %q (supported: openai, gemini, mock)", c.AIProvider)
	}

	if c.AIModel == "" {
		return fmt.Errorf("AI_PROVIDER=%s requires AI_MODEL (e.g. gpt-4o-mini, llama3.1, gemini-2.0-flash)", c.AIProvider)
	}
	return nil
}
