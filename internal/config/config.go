// Package config reads the configuration from the environment.
package config

import (
	"errors"
	"os"
	"strconv"

	"github.com/docusealco/esignature-go-demo/internal/docuseal"
)

// Config is everything the commands read from the environment.
type Config struct {
	Port         string
	DatabaseURL  string
	ClientDir    string
	SecureCookie bool
	Docuseal     docuseal.Config
}

// Load reads the configuration and reports what is missing or malformed.
func Load() (Config, error) {
	cfg := Config{
		Port:        getenv("PORT", "8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		ClientDir:   getenv("CLIENT_DIR", "client/dist"),
		Docuseal: docuseal.Config{
			APIKey:            os.Getenv("DOCUSEAL_API_KEY"),
			UserEmail:         os.Getenv("DOCUSEAL_USER_EMAIL"),
			Host:              getenv("DOCUSEAL_HOST", "docuseal.com"),
			WebhookSecret:     os.Getenv("DOCUSEAL_WEBHOOK_SECRET"),
			WebhookHMACSecret: os.Getenv("DOCUSEAL_WEBHOOK_HMAC_SECRET"),
		},
	}

	if cfg.DatabaseURL == "" {
		return cfg, errors.New("DATABASE_URL is required")
	}

	if value := os.Getenv("SESSION_COOKIE_SECURE"); value != "" {
		secure, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, errors.New("SESSION_COOKIE_SECURE must be true or false")
		}
		cfg.SecureCookie = secure
	}

	return cfg, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
