package config

import (
	"testing"
	"time"
)

func env(values map[string]string) Getenv {
	return func(key string) string { return values[key] }
}

func TestLoadServeDefaults(t *testing.T) {
	cfg, err := LoadServe(env(map[string]string{
		"REMOTE_DEV_DOMAIN":   "rdev.example.com",
		"REMOTE_DEV_USERNAME": "dev@example.com",
	}))
	if err != nil {
		t.Fatalf("LoadServe: %v", err)
	}
	if cfg.Port != DefaultPort {
		t.Errorf("Port = %d, want %d", cfg.Port, DefaultPort)
	}
	if cfg.AuthURL != DefaultAuthURL {
		t.Errorf("AuthURL = %q, want %q", cfg.AuthURL, DefaultAuthURL)
	}
	if cfg.ClientID != DefaultClientID {
		t.Errorf("ClientID = %q, want %q", cfg.ClientID, DefaultClientID)
	}
	if cfg.Workdir != DefaultWorkdir {
		t.Errorf("Workdir = %q, want %q", cfg.Workdir, DefaultWorkdir)
	}
	if cfg.TmuxSession != DefaultTmuxSession {
		t.Errorf("TmuxSession = %q, want %q", cfg.TmuxSession, DefaultTmuxSession)
	}
	if cfg.IdleTimeout != DefaultIdleMinutes*time.Minute {
		t.Errorf("IdleTimeout = %s", cfg.IdleTimeout)
	}
	if cfg.LogLevel != DefaultLogLevel {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, DefaultLogLevel)
	}
	if cfg.SpeechURL != DefaultSpeechURL {
		t.Errorf("SpeechURL = %q, want %q", cfg.SpeechURL, DefaultSpeechURL)
	}
	if cfg.SpeechInterruptProfile != DefaultSpeechInterruptProfile {
		t.Errorf("SpeechInterruptProfile = %q, want %q", cfg.SpeechInterruptProfile, DefaultSpeechInterruptProfile)
	}
}

func TestLoadServeRejectsBadInput(t *testing.T) {
	base := map[string]string{
		"REMOTE_DEV_DOMAIN":   "rdev.example.com",
		"REMOTE_DEV_USERNAME": "dev@example.com",
	}
	cases := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{"missing domain", func(m map[string]string) { delete(m, "REMOTE_DEV_DOMAIN") }},
		{"scheme in domain", func(m map[string]string) { m["REMOTE_DEV_DOMAIN"] = "https://rdev.example.com" }},
		{"single label", func(m map[string]string) { m["REMOTE_DEV_DOMAIN"] = "localhost" }},
		{"missing username", func(m map[string]string) { delete(m, "REMOTE_DEV_USERNAME") }},
		{"short username", func(m map[string]string) { m["REMOTE_DEV_USERNAME"] = "ab" }},
		{"bad auth url", func(m map[string]string) { m["AUTH_URL"] = "auth:8082" }},
		{"bad speech url", func(m map[string]string) { m["REMOTE_DEV_SPEECH_URL"] = "speech:8083" }},
		{"bad interrupt profile", func(m map[string]string) { m["REMOTE_DEV_SPEECH_INTERRUPT_PROFILE"] = "Bad Profile" }},
		{"bad client id", func(m map[string]string) { m["REMOTE_DEV_AUTH_CLIENT_ID"] = "bad client" }},
		{"bad port", func(m map[string]string) { m["REMOTE_DEV_PORT"] = "70000" }},
		{"bad idle", func(m map[string]string) { m["REMOTE_DEV_IDLE_TIMEOUT_MINUTES"] = "0" }},
		{"bad session", func(m map[string]string) { m["REMOTE_DEV_TMUX_SESSION"] = "bad session" }},
		{"bad log level", func(m map[string]string) { m["LOG_LEVEL"] = "verbose" }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := map[string]string{}
			for key, value := range base {
				values[key] = value
			}
			testCase.mutate(values)
			if _, err := LoadServe(env(values)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestLoadHealthcheck(t *testing.T) {
	cfg, err := LoadHealthcheck(env(map[string]string{
		"REMOTE_DEV_WORKDIR":      "/workspaces/project",
		"REMOTE_DEV_TMUX_SESSION": "custom-session",
	}))
	if err != nil {
		t.Fatalf("LoadHealthcheck: %v", err)
	}
	if cfg.TmuxSession != "custom-session" {
		t.Errorf("TmuxSession = %q, want custom-session", cfg.TmuxSession)
	}
	if cfg.Port != DefaultPort {
		t.Errorf("Port = %d, want %d", cfg.Port, DefaultPort)
	}
	cfg, err = LoadHealthcheck(env(map[string]string{
		"REMOTE_DEV_WORKDIR": "/workspaces/project",
		"REMOTE_DEV_PORT":    "9090",
	}))
	if err != nil {
		t.Fatalf("LoadHealthcheck custom port: %v", err)
	}
	if cfg.Port != 9090 {
		t.Errorf("Port = %d, want 9090", cfg.Port)
	}
	if _, err := LoadHealthcheck(env(map[string]string{"REMOTE_DEV_TMUX_SESSION": "bad session"})); err == nil {
		t.Fatal("expected invalid tmux session error")
	}
	if _, err := LoadHealthcheck(env(map[string]string{"REMOTE_DEV_PORT": "70000"})); err == nil {
		t.Fatal("expected invalid port error")
	}
}

func TestLoadSeed(t *testing.T) {
	values := map[string]string{
		"REMOTE_DEV_USERNAME":         "dev@example.com",
		"REMOTE_DEV_PASSWORD":         "a-long-unique-password",
		"AUTH_API_TOKEN":              "token",
		"REMOTE_DEV_SPEECH_API_TOKEN": "speech-token",
	}
	cfg, err := LoadSeed(env(values))
	if err != nil {
		t.Fatalf("LoadSeed: %v", err)
	}
	if cfg.SeedName != "dev@example.com" {
		t.Errorf("SeedName = %q", cfg.SeedName)
	}
	if cfg.SpeechAPIToken != "speech-token" {
		t.Errorf("SpeechAPIToken not loaded")
	}
	if cfg.SpeechURL != DefaultSpeechURL || cfg.SpeechInterruptProfile != DefaultSpeechInterruptProfile {
		t.Errorf("speech defaults = %q/%q", cfg.SpeechURL, cfg.SpeechInterruptProfile)
	}
	if cfg.ClientID != DefaultClientID {
		t.Errorf("ClientID = %q, want %q", cfg.ClientID, DefaultClientID)
	}
	values["REMOTE_DEV_AUTH_CLIENT_ID"] = "my-remote"
	cfg, err = LoadSeed(env(values))
	if err != nil {
		t.Fatalf("LoadSeed custom client: %v", err)
	}
	if cfg.ClientID != "my-remote" {
		t.Errorf("ClientID = %q, want my-remote", cfg.ClientID)
	}
	values["REMOTE_DEV_AUTH_CLIENT_ID"] = ""

	values["REMOTE_DEV_PASSWORD"] = "short"
	if _, err := LoadSeed(env(values)); err == nil {
		t.Fatal("expected short password error")
	}
	values["REMOTE_DEV_PASSWORD"] = "use-a-long-unique-password"
	if _, err := LoadSeed(env(values)); err != nil {
		t.Fatalf("legacy example password must be left to auth policy: %v", err)
	}
	values["REMOTE_DEV_PASSWORD"] = "a-long-unique-password"
	delete(values, "AUTH_API_TOKEN")
	if _, err := LoadSeed(env(values)); err == nil {
		t.Fatal("expected missing token error")
	}
	values["AUTH_API_TOKEN"] = "token"
	delete(values, "REMOTE_DEV_SPEECH_API_TOKEN")
	if _, err := LoadSeed(env(values)); err == nil {
		t.Fatal("expected missing speech token error")
	}
}

func TestValidateDomain(t *testing.T) {
	valid := []string{"rdev.example.com", "a-b.example", "x.y.z.example.org"}
	for _, domain := range valid {
		if err := ValidateDomain(domain); err != nil {
			t.Errorf("ValidateDomain(%q) = %v", domain, err)
		}
	}
	invalid := []string{"", "localhost", "https://rdev.example.com", "rdev.example.com:443", "-bad.example.com", "bad-.example.com", "rdev..example.com"}
	for _, domain := range invalid {
		if err := ValidateDomain(domain); err == nil {
			t.Errorf("ValidateDomain(%q) should fail", domain)
		}
	}
}
