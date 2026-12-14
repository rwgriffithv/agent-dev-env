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
	speechPurposeSTT = "speech_stt"
	speechPurposeKWS = "speech_kws"
	speechPurposeTTS = "speech_tts"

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

type speechKWSCapability struct {
	Token             string `json:"token"`
	ExpiresAt         int64  `json:"expiresAt"`
	KeywordProfile    string `json:"keywordProfile"`
	MaxSessionSeconds int    `json:"maxSessionSeconds"`
}

type speechTTSCapability struct {
	Token       string `json:"token"`
	ExpiresAt   int64  `json:"expiresAt"`
	MaxChars    int    `json:"maxChars"`
	MaxRequests int    `json:"maxRequests"`
}

type speechCapabilityResponse struct {
	STT   *speechSTTCapability `json:"stt,omitempty"`
	KWS   *speechKWSCapability `json:"kws,omitempty"`
	TTS   *speechTTSCapability `json:"tts,omitempty"`
	Modes []string             `json:"modes"`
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

	profile := strings.TrimSpace(s.Config.SpeechKWSProfile)
	tasks := []speechMintTask{
		{
			purpose: speechPurposeSTT,
			claims:  map[string]any{"max_session_seconds": speechMaxSessionSeconds},
		},
	}
	if profile != "" {
		tasks = append(tasks, speechMintTask{
			purpose: speechPurposeKWS,
			claims: map[string]any{
				"kws_profile":         profile,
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
	if kws := mintedByPurpose[speechPurposeKWS]; kws != nil {
		response.KWS = &speechKWSCapability{
			Token:             kws.Token,
			ExpiresAt:         kws.ExpiresAt,
			KeywordProfile:    profile,
			MaxSessionSeconds: speechMaxSessionSeconds,
		}
		response.Modes = append(response.Modes, "kws")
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
