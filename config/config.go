// Configuration loading from environment variables and .env files
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/zidane0000/ai-interview-platform/utils"
)

// Config holds all application configuration
type Config struct {
	// Server configuration
	Port            string
	ShutdownTimeout time.Duration

	// Database configuration
	DatabaseURL string

	// AllowPrivateBaseURL lets a user-supplied custom AI base URL (X-OpenAI-Base-URL)
	// reach private, loopback and link-local addresses, and use plain http.
	// Enable it only for a server that runs on your own machine, for example to use a
	// local Ollama. On a shared server it allows SSRF into the internal network.
	AllowPrivateBaseURL bool

	// TODO: Add more AI providers
	// TODO: Add file upload configuration
	// TODO: Add security configuration
	// TODO: Add logging configuration
	// TODO: Add internationalization configuration
	// TODO: Add email/notification configuration
}

// LoadConfig loads configuration from environment variables
func LoadConfig() (*Config, error) {
	// Load .env file (ignore error if file doesn't exist)
	_ = godotenv.Load()

	cfg := &Config{
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		Port:            utils.GetEnvString("PORT", "8080"),
		ShutdownTimeout: utils.GetEnvDuration("SHUTDOWN_TIMEOUT", 30*time.Second),
	}

	// Parsed strictly: a typo such as "yes" must not silently change a security setting
	if raw := strings.TrimSpace(os.Getenv("AI_ALLOW_PRIVATE_BASE_URL")); raw != "" {
		allow, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("AI_ALLOW_PRIVATE_BASE_URL must be true or false, got %q", raw)
		}
		cfg.AllowPrivateBaseURL = allow
	}

	// TODO: Load file upload configuration(cfg.UploadPath, cfg.MaxFileSize)
	// TODO: Load security configuration(cfg.JWTSecret, cfg.CORSOrigins)
	// TODO: Validate file paths and create directories if needed
	// TODO: Validate email configuration if notifications are enabled
	// TODO: Load configuration from config files (YAML, JSON, TOML)
	// TODO: Add configuration hot-reloading capability
	// TODO: Add configuration validation with detailed error messages

	return cfg, nil
}

// TODO: Add configuration for different environments (dev, staging, prod)
// TODO: Add configuration documentation and examples
// TODO: Add configuration schema validation
// TODO: Add sensitive data masking in logs
