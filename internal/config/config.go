package config

import (
	"errors"
	"os"
)

type Config struct {
	Port                                                 string
	DatabaseURL                                          string
	SessionSecret                                        string
	AppBaseURL                                           string // public URL; https means cookies are marked Secure
	BytidAPIKey                                          string
	BytidBaseURL                                         string
	ProviderMode                                         string
	HePaidBaseURL                                        string
	HePaidSecretKey                                      string
	CronSecret                                           string
	SMTPHost, SMTPPort, SMTPUser, SMTPPassword, SMTPFrom string
	EmailTransport                                       string
	ZeptoAPIURL                                          string
}

func Load() (Config, error) {
	cfg := Config{
		Port:            getenv("PORT", "8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		SessionSecret:   os.Getenv("SESSION_SECRET"),
		AppBaseURL:      getenv("APP_BASE_URL", "http://localhost:8080"),
		BytidAPIKey:     os.Getenv("BYTID_API_KEY"),
		BytidBaseURL:    getenv("BYTID_BASE_URL", "https://api.bytid.com/v1"),
		ProviderMode:    getenv("PROVIDER_MODE", "simulated"),
		HePaidBaseURL:   os.Getenv("HEPAID_BASE_URL"),
		HePaidSecretKey: os.Getenv("HEPAID_SECRET_KEY"),
		CronSecret:      os.Getenv("CRON_SECRET"),
		SMTPHost:        os.Getenv("SMTP_HOST"),
		SMTPPort:        getenv("SMTP_PORT", "587"),
		SMTPUser:        getenv("SMTP_USER", "emailapikey"),
		SMTPPassword:    os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:        os.Getenv("SMTP_FROM"),
		EmailTransport:  getenv("EMAIL_TRANSPORT", "smtp"),
		ZeptoAPIURL:     os.Getenv("ZEPTOMAIL_API_URL"),
	}

	if cfg.DatabaseURL == "" {
		return cfg, errors.New("DATABASE_URL is required")
	}

	if cfg.SessionSecret == "" {
		return cfg, errors.New("SESSION_SECRET is required")
	}

	if cfg.CronSecret != "" && len(cfg.CronSecret) < 16 {
		return cfg, errors.New("CRON_SECRET must be at least 16 characters")
	}

	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
