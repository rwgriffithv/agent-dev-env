package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type fakeSpeech struct {
	mu             sync.Mutex
	token          string
	contract       SpeechContract
	profiles       map[string]SpeechPhraseProfile
	contractStatus int
	profileStatus  int
}

func testSpeechContract() SpeechContract {
	return SpeechContract{
		Version:  1,
		Audience: "speech",
		Purposes: []SpeechPurpose{
			{
				Name: "speech_stt", Description: "Stream STT.", Audience: "speech",
				DefaultTTLSeconds: 600, MaxTTLSeconds: 3600,
				ClaimSchema:       json.RawMessage(`{"required":["max_session_seconds"],"properties":{"max_session_seconds":{"type":"integer","minimum":60,"maximum":3600}}}`),
				MaxMintsPerMinute: 120,
			},
			{
				Name: "speech_interrupt", Description: "Stream confirmed interrupt phrases.", Audience: "speech",
				DefaultTTLSeconds: 600, MaxTTLSeconds: 3600,
				ClaimSchema:       json.RawMessage(`{"required":["phrase_profile","max_session_seconds"],"properties":{"phrase_profile":{"type":"string"},"max_session_seconds":{"type":"integer","minimum":60,"maximum":3600}}}`),
				MaxMintsPerMinute: 120,
			},
			{
				Name: "speech_phrases", Description: "Stream STT with detection-only phrase matches.", Audience: "speech",
				DefaultTTLSeconds: 600, MaxTTLSeconds: 3600,
				ClaimSchema:       json.RawMessage(`{"required":["phrase_profile","max_session_seconds"],"properties":{"phrase_profile":{"type":"string"},"max_session_seconds":{"type":"integer","minimum":60,"maximum":3600}}}`),
				MaxMintsPerMinute: 120,
			},
			{
				Name: "speech_tts", Description: "Synthesize speech.", Audience: "speech",
				DefaultTTLSeconds: 600, MaxTTLSeconds: 3600,
				ClaimSchema:       json.RawMessage(`{"required":["max_chars","max_requests"],"properties":{"max_chars":{"type":"integer","minimum":1,"maximum":4000},"max_requests":{"type":"integer","minimum":1,"maximum":1000}}}`),
				MaxMintsPerMinute: 120,
			},
		},
	}
}

func newFakeSpeechServer(t *testing.T) (*fakeSpeech, *httptest.Server) {
	t.Helper()
	fake := &fakeSpeech{
		token:    "speech-token",
		contract: testSpeechContract(),
		profiles: map[string]SpeechPhraseProfile{"interrupt": {ID: "interrupt", Enabled: true}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /speech/api/v1/capability-contract", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fake.token {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		fake.mu.Lock()
		status := fake.contractStatus
		contract := fake.contract
		fake.mu.Unlock()
		if status != 0 {
			writeError(w, status, "forced")
			return
		}
		writeJSON(w, http.StatusOK, contract)
	})
	mux.HandleFunc("GET /speech/api/v1/phrase-profiles/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fake.token {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		fake.mu.Lock()
		status := fake.profileStatus
		profile, ok := fake.profiles[r.PathValue("id")]
		fake.mu.Unlock()
		if status != 0 {
			writeError(w, status, "forced")
			return
		}
		if !ok {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		writeJSON(w, http.StatusOK, profile)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return fake, server
}

func speechSeedConfig(authURL, speechURL string) SeedConfig {
	return SeedConfig{
		Username:               "dev@example.com",
		Password:               "a-long-unique-password",
		Name:                   "Remote Dev",
		ClientID:               "remote-dev",
		SpeechURL:              speechURL,
		SpeechAPIToken:         "speech-token",
		SpeechInterruptProfile: "interrupt",
	}
}

func authPurposeFromSpeech(purpose SpeechPurpose, service, session []string) *AuthPurpose {
	return &AuthPurpose{
		Name:                 purpose.Name,
		Audience:             purpose.Audience,
		Description:          purpose.Description,
		DefaultTTLSeconds:    purpose.DefaultTTLSeconds,
		MaxTTLSeconds:        purpose.MaxTTLSeconds,
		ClaimSchema:          string(purpose.ClaimSchema),
		Revocable:            purpose.Revocable,
		RequireIntrospection: purpose.RequireIntrospection,
		MaxMintsPerMinute:    purpose.MaxMintsPerMinute,
		Enabled:              true,
		ServiceMinters:       append([]string{}, service...),
		SessionMinters:       append([]string{}, session...),
	}
}

func TestSeedRegistersSpeechPurposesAndIsIdempotent(t *testing.T) {
	fakeAuth, authServer := newFakeAuthServer(t)
	_, speechServer := newFakeSpeechServer(t)
	seed := speechSeedConfig(authServer.URL, speechServer.URL)

	for attempt := 0; attempt < 2; attempt++ {
		if err := SeedReconcile(context.Background(), seedClient(authServer.URL), seed, testLogger()); err != nil {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
	}
	fakeAuth.mu.Lock()
	defer fakeAuth.mu.Unlock()
	if len(fakeAuth.purposes) != 4 {
		t.Fatalf("purposes = %d, want 4", len(fakeAuth.purposes))
	}
	if fakeAuth.purposeCalls != 4 {
		t.Fatalf("purpose writes = %d, want 4 (second run must be a no-op)", fakeAuth.purposeCalls)
	}
	if fakeAuth.purposes["speech_phrases"] == nil {
		t.Fatal("seed did not register speech_phrases")
	}
	for name, purpose := range fakeAuth.purposes {
		if len(purpose.ServiceMinters) != 0 {
			t.Errorf("%s service minters = %v", name, purpose.ServiceMinters)
		}
		if len(purpose.SessionMinters) != 1 || purpose.SessionMinters[0] != "remote-dev" {
			t.Errorf("%s session minters = %v", name, purpose.SessionMinters)
		}
		if purpose.ClaimSchema == "" || !purpose.Enabled {
			t.Errorf("%s = %+v", name, *purpose)
		}
	}
}

func TestSeedPreservesExtraMintersAndOnlyAddsRemoteDev(t *testing.T) {
	fakeAuth, authServer := newFakeAuthServer(t)
	fakeSpeech, speechServer := newFakeSpeechServer(t)
	contract := fakeSpeech.contract
	fakeAuth.mu.Lock()
	fakeAuth.purposes[contract.Purposes[0].Name] = authPurposeFromSpeech(
		contract.Purposes[0], []string{"media"}, []string{"other-app"},
	)
	fakeAuth.mu.Unlock()

	if err := SeedReconcile(context.Background(), seedClient(authServer.URL),
		speechSeedConfig(authServer.URL, speechServer.URL), testLogger()); err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fakeAuth.mu.Lock()
	purpose := fakeAuth.purposes[contract.Purposes[0].Name]
	fakeAuth.mu.Unlock()
	if len(purpose.ServiceMinters) != 1 || purpose.ServiceMinters[0] != "media" {
		t.Errorf("service minters = %v", purpose.ServiceMinters)
	}
	if len(purpose.SessionMinters) != 2 || purpose.SessionMinters[0] != "other-app" ||
		purpose.SessionMinters[1] != "remote-dev" {
		t.Errorf("session minters = %v", purpose.SessionMinters)
	}
}

func TestSeedFailsClosedOnSpeechOwnedDrift(t *testing.T) {
	fakeAuth, authServer := newFakeAuthServer(t)
	fakeSpeech, speechServer := newFakeSpeechServer(t)
	contract := fakeSpeech.contract
	drifted := authPurposeFromSpeech(contract.Purposes[0], nil, []string{"remote-dev"})
	drifted.Audience = "other"
	fakeAuth.mu.Lock()
	fakeAuth.purposes[contract.Purposes[0].Name] = drifted
	fakeAuth.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(authServer.URL),
		speechSeedConfig(authServer.URL, speechServer.URL), testLogger())
	if err == nil || !strings.Contains(err.Error(), "drift") {
		t.Fatalf("err = %v, want drift error", err)
	}
	fakeAuth.mu.Lock()
	defer fakeAuth.mu.Unlock()
	if fakeAuth.purposes[contract.Purposes[0].Name].Audience != "other" {
		t.Fatal("seed overwrote a drifted purpose")
	}
	if fakeAuth.purposeCalls != 0 {
		t.Fatalf("purpose writes = %d, want 0", fakeAuth.purposeCalls)
	}
}

func TestSeedRecoversFromMinterUpdateFailure(t *testing.T) {
	fakeAuth, authServer := newFakeAuthServer(t)
	fakeSpeech, speechServer := newFakeSpeechServer(t)
	contract := fakeSpeech.contract
	fakeAuth.mu.Lock()
	fakeAuth.purposes[contract.Purposes[0].Name] = authPurposeFromSpeech(contract.Purposes[0], nil, nil)
	fakeAuth.minterStatus = http.StatusInternalServerError
	fakeAuth.mu.Unlock()

	seed := speechSeedConfig(authServer.URL, speechServer.URL)
	err := SeedReconcile(context.Background(), seedClient(authServer.URL), seed, testLogger())
	if err == nil || !strings.Contains(err.Error(), "minters") {
		t.Fatalf("err = %v, want minter failure", err)
	}
	fakeAuth.mu.Lock()
	fakeAuth.minterStatus = 0
	fakeAuth.mu.Unlock()

	if err := SeedReconcile(context.Background(), seedClient(authServer.URL), seed, testLogger()); err != nil {
		t.Fatalf("retry: %v", err)
	}
	fakeAuth.mu.Lock()
	defer fakeAuth.mu.Unlock()
	if !containsString(fakeAuth.purposes[contract.Purposes[0].Name].SessionMinters, "remote-dev") {
		t.Fatal("retry did not add the remote-dev minter")
	}
}

func TestSeedFailsWhenSpeechPhraseProfileIsMissingOrDisabled(t *testing.T) {
	for name, mutate := range map[string]func(*fakeSpeech){
		"missing":  func(f *fakeSpeech) { delete(f.profiles, "interrupt") },
		"disabled": func(f *fakeSpeech) { f.profiles["interrupt"] = SpeechPhraseProfile{ID: "interrupt", Enabled: false} },
	} {
		t.Run(name, func(t *testing.T) {
			fakeSpeech, speechServer := newFakeSpeechServer(t)
			_, authServer := newFakeAuthServer(t)
			fakeSpeech.mu.Lock()
			mutate(fakeSpeech)
			fakeSpeech.mu.Unlock()
			err := SeedReconcile(context.Background(), seedClient(authServer.URL),
				speechSeedConfig(authServer.URL, speechServer.URL), testLogger())
			if err == nil || !strings.Contains(err.Error(), "interrupt") {
				t.Fatalf("err = %v, want profile error", err)
			}
		})
	}
}

func TestSeedFailsClosedWhenSpeechContractIsUnavailableOrInvalid(t *testing.T) {
	for name, prepare := range map[string]func(*fakeSpeech){
		"unavailable": func(f *fakeSpeech) { f.contractStatus = http.StatusServiceUnavailable },
		"invalid": func(f *fakeSpeech) {
			f.contract.Version = 2
		},
	} {
		t.Run(name, func(t *testing.T) {
			fakeSpeech, speechServer := newFakeSpeechServer(t)
			_, authServer := newFakeAuthServer(t)
			fakeSpeech.mu.Lock()
			prepare(fakeSpeech)
			fakeSpeech.mu.Unlock()
			err := SeedReconcile(context.Background(), seedClient(authServer.URL),
				speechSeedConfig(authServer.URL, speechServer.URL), testLogger())
			if err == nil || !strings.Contains(err.Error(), "speech") {
				t.Fatalf("err = %v, want speech contract error", err)
			}
		})
	}
}

func TestSeedRequiresSpeechTokenWhenSpeechURLIsSet(t *testing.T) {
	_, authServer := newFakeAuthServer(t)
	seed := speechSeedConfig(authServer.URL, "http://speech.invalid")
	seed.SpeechAPIToken = ""
	err := SeedReconcile(context.Background(), seedClient(authServer.URL), seed, testLogger())
	if err == nil || !strings.Contains(err.Error(), "speech API token") {
		t.Fatalf("err = %v, want token error", err)
	}
}

func TestMintCapabilityUsesSessionBearer(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	client := seedClient(server.URL)
	minted, err := client.MintCapability(context.Background(), "session-1", "speech_tts",
		map[string]any{"max_chars": float64(1000), "max_requests": float64(100)}, 600)
	if err != nil {
		t.Fatalf("MintCapability: %v", err)
	}
	if minted.Token != "token-speech_tts" || minted.ExpiresAt <= 0 {
		t.Fatalf("minted = %+v", minted)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.mintAuth != "Bearer session-1" {
		t.Fatalf("Authorization = %q", fake.mintAuth)
	}
	if fake.mintBody["purpose"] != "speech_tts" {
		t.Fatalf("body = %+v", fake.mintBody)
	}
	if _, err := client.MintCapability(context.Background(), "", "speech_stt", nil, 600); err == nil {
		t.Fatal("expected missing-session error")
	}
}
