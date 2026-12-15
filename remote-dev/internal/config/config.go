// Package config loads and validates remote-dev configuration from the
// process environment. Each subcommand validates only the values it uses, so
// the long-running app never receives (and never parses) seed secrets.
package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultAuthURL                = "http://auth:8082"
	DefaultClientID               = "remote-dev"
	DefaultPort                   = 8080
	DefaultWorkdir                = "/workspaces/project"
	DefaultTmuxSession            = "remote-dev"
	DefaultIdleMinutes            = 30
	DefaultLogLevel               = "info"
	DefaultSpeechURL              = "http://speech:8083"
	DefaultSpeechInterruptProfile = "interrupt"
	maxIdleMinutes                = 1440
	maxPasswordLength             = 1024
	minPasswordLength             = 8
)

// Getenv mirrors os.Getenv so tests can inject a map-backed function.
type Getenv func(string) string

// Config is the runtime configuration for the remote-dev binary.
type Config struct {
	Domain       string
	Username     string
	Password     string
	SeedName     string
	AuthURL      string
	AuthAPIToken string
	ClientID     string
	Port         int
	Workdir      string
	TmuxSession  string
	IdleTimeout  time.Duration
	LogLevel     string

	// Speech is the self-hosted speech service. The speech management token
	// is seed-only; the long-running server never reads it.
	SpeechURL              string
	SpeechAPIToken         string
	SpeechInterruptProfile string
}

var (
	// The auth service accepts these username characters; mirror its rule so
	// a typo is caught before the seed job creates an unusable account.
	usernamePattern   = regexp.MustCompile(`^[A-Za-z0-9._@+-]{3,254}$`)
	labelPattern      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	sessionPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	phraseProfileName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

func stringEnv(getenv Getenv, name, fallback string) string {
	if raw := strings.TrimSpace(getenv(name)); raw != "" {
		return raw
	}
	return fallback
}

func intEnv(getenv Getenv, name string, fallback int) (int, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	return value, nil
}

func portEnv(getenv Getenv) (int, error) {
	port, err := intEnv(getenv, "REMOTE_DEV_PORT", DefaultPort)
	if err != nil {
		return 0, err
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("REMOTE_DEV_PORT must be between 1 and 65535")
	}
	return port, nil
}

func logLevelEnv(getenv Getenv) (string, error) {
	level := strings.ToLower(stringEnv(getenv, "LOG_LEVEL", DefaultLogLevel))
	switch level {
	case "debug", "info", "warn", "error":
		return level, nil
	default:
		return "", fmt.Errorf("LOG_LEVEL must be one of debug, info, warn, or error")
	}
}

// ValidateDomain accepts a bare DNS hostname: lowercase labels separated by
// dots, no scheme, path, port, or wildcard. It deliberately rejects values
// that look like URLs so a copy/paste mistake cannot produce a broken tunnel.
func ValidateDomain(domain string) error {
	if domain == "" {
		return fmt.Errorf("REMOTE_DEV_DOMAIN is required")
	}
	if len(domain) > 253 {
		return fmt.Errorf("REMOTE_DEV_DOMAIN is longer than 253 characters")
	}
	if strings.ContainsAny(domain, "/:@ \t\r\n") {
		return fmt.Errorf("REMOTE_DEV_DOMAIN must be a bare hostname (no scheme, port, or path)")
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return fmt.Errorf("REMOTE_DEV_DOMAIN must be a fully-qualified hostname such as rdev.example.com")
	}
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return fmt.Errorf("REMOTE_DEV_DOMAIN contains an invalid label %q", label)
		}
	}
	return nil
}

// ValidateUsername mirrors the auth service's username rule.
func ValidateUsername(username string) error {
	if username == "" {
		return fmt.Errorf("REMOTE_DEV_USERNAME is required")
	}
	if !usernamePattern.MatchString(username) {
		return fmt.Errorf("REMOTE_DEV_USERNAME must be 3-254 characters of letters, digits, dot, underscore, at, plus, or hyphen")
	}
	return nil
}

func validateAuthURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("AUTH_URL is invalid: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("AUTH_URL must use http or https")
	}
	if parsed.Host == "" {
		return fmt.Errorf("AUTH_URL must include a host")
	}
	return nil
}

func validateSpeechURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("REMOTE_DEV_SPEECH_URL is invalid: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("REMOTE_DEV_SPEECH_URL must use http or https")
	}
	if parsed.Host == "" {
		return fmt.Errorf("REMOTE_DEV_SPEECH_URL must include a host")
	}
	return nil
}

func speechInterruptProfile(getenv Getenv) (string, error) {
	value := strings.TrimSpace(stringEnv(getenv, "REMOTE_DEV_SPEECH_INTERRUPT_PROFILE", DefaultSpeechInterruptProfile))
	if !phraseProfileName.MatchString(value) {
		return "", fmt.Errorf("REMOTE_DEV_SPEECH_INTERRUPT_PROFILE must match %s", phraseProfileName)
	}
	return value, nil
}

// validateClientID mirrors the auth service's client-id rule so a typo fails
// before the seed registers an unusable client.
func validateClientID(value string) error {
	if value == "" || len(value) > 128 {
		return fmt.Errorf("REMOTE_DEV_AUTH_CLIENT_ID must be 1-128 characters")
	}
	for _, char := range value {
		if !validClientIDChar(char) {
			return fmt.Errorf("REMOTE_DEV_AUTH_CLIENT_ID may contain only letters, digits, dot, underscore, or hyphen")
		}
	}
	return nil
}

func validClientIDChar(char rune) bool {
	return char == '-' || char == '_' || char == '.' ||
		(char >= 'a' && char <= 'z') ||
		(char >= 'A' && char <= 'Z') ||
		(char >= '0' && char <= '9')
}

func clientID(getenv Getenv) (string, error) {
	value := strings.TrimSpace(stringEnv(getenv, "REMOTE_DEV_AUTH_CLIENT_ID", DefaultClientID))
	if err := validateClientID(value); err != nil {
		return "", err
	}
	return value, nil
}

func validateWorkdir(raw string) error {
	if !strings.HasPrefix(raw, "/") {
		return fmt.Errorf("REMOTE_DEV_WORKDIR must be an absolute path")
	}
	if strings.ContainsRune(raw, '\x00') {
		return fmt.Errorf("REMOTE_DEV_WORKDIR contains a NUL byte")
	}
	return nil
}

func common(getenv Getenv) (Config, error) {
	authURL := stringEnv(getenv, "AUTH_URL", DefaultAuthURL)
	if err := validateAuthURL(authURL); err != nil {
		return Config{}, err
	}
	port, err := portEnv(getenv)
	if err != nil {
		return Config{}, err
	}
	workdir := stringEnv(getenv, "REMOTE_DEV_WORKDIR", DefaultWorkdir)
	if err := validateWorkdir(workdir); err != nil {
		return Config{}, err
	}
	tmuxSession := stringEnv(getenv, "REMOTE_DEV_TMUX_SESSION", DefaultTmuxSession)
	if !sessionPattern.MatchString(tmuxSession) {
		return Config{}, fmt.Errorf("REMOTE_DEV_TMUX_SESSION must be 1-64 characters of letters, digits, underscore, or hyphen")
	}
	idleMinutes, err := intEnv(getenv, "REMOTE_DEV_IDLE_TIMEOUT_MINUTES", DefaultIdleMinutes)
	if err != nil {
		return Config{}, err
	}
	if idleMinutes < 1 || idleMinutes > maxIdleMinutes {
		return Config{}, fmt.Errorf("REMOTE_DEV_IDLE_TIMEOUT_MINUTES must be between 1 and %d", maxIdleMinutes)
	}
	logLevel, err := logLevelEnv(getenv)
	if err != nil {
		return Config{}, err
	}
	speechURL := stringEnv(getenv, "REMOTE_DEV_SPEECH_URL", DefaultSpeechURL)
	if err := validateSpeechURL(speechURL); err != nil {
		return Config{}, err
	}
	profile, err := speechInterruptProfile(getenv)
	if err != nil {
		return Config{}, err
	}
	return Config{
		AuthURL:                strings.TrimSuffix(authURL, "/"),
		Port:                   port,
		Workdir:                workdir,
		TmuxSession:            tmuxSession,
		IdleTimeout:            time.Duration(idleMinutes) * time.Minute,
		LogLevel:               logLevel,
		SpeechURL:              strings.TrimSuffix(speechURL, "/"),
		SpeechInterruptProfile: profile,
	}, nil
}

// LoadServe returns the configuration for the browser-facing server.
func LoadServe(getenv Getenv) (Config, error) {
	cfg, err := common(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.Domain = strings.ToLower(stringEnv(getenv, "REMOTE_DEV_DOMAIN", ""))
	if err := ValidateDomain(cfg.Domain); err != nil {
		return Config{}, err
	}
	cfg.Username = strings.TrimSpace(stringEnv(getenv, "REMOTE_DEV_USERNAME", ""))
	if err := ValidateUsername(cfg.Username); err != nil {
		return Config{}, err
	}
	cfg.ClientID, err = clientID(getenv)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadSeed returns the configuration for the one-shot account seed.
func LoadSeed(getenv Getenv) (Config, error) {
	cfg, err := common(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.Username = strings.TrimSpace(stringEnv(getenv, "REMOTE_DEV_USERNAME", ""))
	if err := ValidateUsername(cfg.Username); err != nil {
		return Config{}, err
	}
	cfg.ClientID, err = clientID(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.Password = getenv("REMOTE_DEV_PASSWORD")
	if cfg.Password == "" {
		return Config{}, fmt.Errorf("REMOTE_DEV_PASSWORD is required for seeding")
	}
	if len(cfg.Password) < minPasswordLength {
		return Config{}, fmt.Errorf("REMOTE_DEV_PASSWORD must be at least %d characters", minPasswordLength)
	}
	if len(cfg.Password) > maxPasswordLength {
		return Config{}, fmt.Errorf("REMOTE_DEV_PASSWORD must be at most %d characters", maxPasswordLength)
	}
	cfg.AuthAPIToken = strings.TrimSpace(getenv("AUTH_API_TOKEN"))
	if cfg.AuthAPIToken == "" {
		return Config{}, fmt.Errorf("AUTH_API_TOKEN is required for seeding")
	}
	cfg.SpeechAPIToken = strings.TrimSpace(getenv("REMOTE_DEV_SPEECH_API_TOKEN"))
	if cfg.SpeechAPIToken == "" {
		return Config{}, fmt.Errorf("REMOTE_DEV_SPEECH_API_TOKEN is required for seeding")
	}
	cfg.SeedName = strings.TrimSpace(stringEnv(getenv, "REMOTE_DEV_SEED_NAME", cfg.Username))
	if len(cfg.SeedName) > 128 {
		return Config{}, fmt.Errorf("REMOTE_DEV_SEED_NAME must be at most 128 characters")
	}
	return cfg, nil
}

// LoadHealthcheck returns the configuration needed by the healthcheck
// subcommand. It intentionally does not require auth or domain values so a
// login outage cannot flap the container.
func LoadHealthcheck(getenv Getenv) (Config, error) {
	workdir := stringEnv(getenv, "REMOTE_DEV_WORKDIR", DefaultWorkdir)
	if err := validateWorkdir(workdir); err != nil {
		return Config{}, err
	}
	// The healthcheck probes the same HTTP listener `serve` binds, so the port
	// must use the same validation and default.
	port, err := portEnv(getenv)
	if err != nil {
		return Config{}, err
	}
	// Load the same session name `serve` uses. Check ignores it today, but
	// keeping the two configurations in sync stops a later backend check from
	// silently validating a different session than the app runs.
	tmuxSession := stringEnv(getenv, "REMOTE_DEV_TMUX_SESSION", DefaultTmuxSession)
	if !sessionPattern.MatchString(tmuxSession) {
		return Config{}, fmt.Errorf("REMOTE_DEV_TMUX_SESSION must be 1-64 characters of letters, digits, underscore, or hyphen")
	}
	return Config{Workdir: workdir, Port: port, TmuxSession: tmuxSession}, nil
}
