package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/rwgriffithv/agent-dev-env/remote-dev/internal/identity"
)

const (
	speechPurposeSTT       = "speech_stt"
	speechPurposeInterrupt = "speech_interrupt"
	speechPurposeTTS       = "speech_tts"

	// Bounded claims for every minted capability. The speech service clamps
	// these against its live settings, so the BFF never needs to read them.
	speechCapabilityTTLSeconds = 600
	speechMaxSessionSeconds    = 600
	speechTTSMaxChars          = 1000
	speechTTSMaxRequests       = 100
)

type speechSTTCapability struct {
	Token             string `json:"token"`
	ExpiresAt         int64  `json:"expiresAt"`
	MaxSessionSeconds int    `json:"maxSessionSeconds"`
}

type speechInterruptCapability struct {
	Token             string `json:"token"`
	ExpiresAt         int64  `json:"expiresAt"`
	PhraseProfile     string `json:"phraseProfile"`
	MaxSessionSeconds int    `json:"maxSessionSeconds"`
}

type speechTTSCapability struct {
	Token       string `json:"token"`
	ExpiresAt   int64  `json:"expiresAt"`
	MaxChars    int    `json:"maxChars"`
	MaxRequests int    `json:"maxRequests"`
}

type speechCapabilityResponse struct {
	STT       *speechSTTCapability       `json:"stt,omitempty"`
	Interrupt *speechInterruptCapability `json:"interrupt,omitempty"`
	TTS       *speechTTSCapability       `json:"tts,omitempty"`
	Modes     []string                   `json:"modes"`
}

type speechMintTask struct {
	purpose string
	claims  map[string]any
}

type speechMintOutcome struct {
	purpose string
	minted  *identity.MintedCapability
	err     error
}

// speechCapability mints the deployment's configured speech capabilities from
// the signed-in browser session. The browser never holds the auth session
// token, the management tokens, or the profile schema; it receives only the
// short-lived capability tokens. Any required mint failure fails the whole
// response closed rather than returning a partial capability set.
func (s *Server) speechCapability(w http.ResponseWriter, r *http.Request) {
	session, err := s.authorizeAPISession(w, r)
	if err != nil {
		return
	}

	response := speechCapabilityResponse{Modes: []string{}}
	if strings.TrimSpace(s.Config.SpeechURL) == "" {
		s.writeJSON(w, http.StatusOK, response)
		return
	}

	profile := strings.TrimSpace(s.Config.SpeechInterruptProfile)
	tasks := []speechMintTask{
		{
			purpose: speechPurposeSTT,
			claims:  map[string]any{"max_session_seconds": speechMaxSessionSeconds},
		},
	}
	if profile != "" {
		tasks = append(tasks, speechMintTask{
			purpose: speechPurposeInterrupt,
			claims: map[string]any{
				"phrase_profile":      profile,
				"max_session_seconds": speechMaxSessionSeconds,
			},
		})
	}
	tasks = append(tasks, speechMintTask{
		purpose: speechPurposeTTS,
		claims: map[string]any{
			"max_chars":    speechTTSMaxChars,
			"max_requests": speechTTSMaxRequests,
		},
	})

	// The app mints all configured purposes in parallel. Each call is bounded
	// by the same timeout, and every result is collected before responding.
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	outcomes := make(chan speechMintOutcome, len(tasks))
	for _, task := range tasks {
		go func(task speechMintTask) {
			minted, mintErr := s.Auth.MintCapability(
				ctx, session.Token, task.purpose, task.claims, speechCapabilityTTLSeconds)
			outcomes <- speechMintOutcome{purpose: task.purpose, minted: minted, err: mintErr}
		}(task)
	}

	mintedByPurpose := make(map[string]*identity.MintedCapability, len(tasks))
	var mintErr error
	for range tasks {
		outcome := <-outcomes
		if outcome.err != nil {
			mintErr = errors.Join(mintErr, outcome.err)
			continue
		}
		mintedByPurpose[outcome.purpose] = outcome.minted
	}
	if mintErr != nil {
		s.Logger.Error("speech capability mint failed", "err", mintErr, "client", ClientIP(r))
		s.writeJSON(w, http.StatusServiceUnavailable, apiResult{Error: "speech_unavailable"})
		return
	}

	if stt := mintedByPurpose[speechPurposeSTT]; stt != nil {
		response.STT = &speechSTTCapability{
			Token:             stt.Token,
			ExpiresAt:         stt.ExpiresAt,
			MaxSessionSeconds: speechMaxSessionSeconds,
		}
		response.Modes = append(response.Modes, "stt")
	}
	if interrupt := mintedByPurpose[speechPurposeInterrupt]; interrupt != nil {
		response.Interrupt = &speechInterruptCapability{
			Token:             interrupt.Token,
			ExpiresAt:         interrupt.ExpiresAt,
			PhraseProfile:     profile,
			MaxSessionSeconds: speechMaxSessionSeconds,
		}
		response.Modes = append(response.Modes, "interrupt")
	}
	if tts := mintedByPurpose[speechPurposeTTS]; tts != nil {
		response.TTS = &speechTTSCapability{
			Token:       tts.Token,
			ExpiresAt:   tts.ExpiresAt,
			MaxChars:    speechTTSMaxChars,
			MaxRequests: speechTTSMaxRequests,
		}
	}

	s.writeJSON(w, http.StatusOK, response)
}
