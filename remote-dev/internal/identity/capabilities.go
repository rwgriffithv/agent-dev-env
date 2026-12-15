package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var purposeNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)

// AuthPurpose is the auth management API's capability purpose shape. The
// claim schema is stored as canonical JSON text, unlike the speech contract
// that carries it as a JSON object.
type AuthPurpose struct {
	Name                 string   `json:"name"`
	Audience             string   `json:"audience"`
	Description          string   `json:"description"`
	DefaultTTLSeconds    int      `json:"defaultTtlSeconds"`
	MaxTTLSeconds        int      `json:"maxTtlSeconds"`
	ClaimSchema          string   `json:"claimSchema"`
	Revocable            bool     `json:"revocable"`
	RequireIntrospection bool     `json:"requireIntrospection"`
	MaxMintsPerMinute    int      `json:"maxMintsPerMinute"`
	Enabled              bool     `json:"enabled"`
	ServiceMinters       []string `json:"serviceMinters"`
	SessionMinters       []string `json:"sessionMinters"`
}

// PurposeInput is the complete purpose upsert body. The seed owns the
// speech-defined fields and preserves existing minters when updating them.
type PurposeInput struct {
	Audience             string          `json:"audience"`
	Description          string          `json:"description,omitempty"`
	DefaultTTLSeconds    int             `json:"defaultTtlSeconds"`
	MaxTTLSeconds        int             `json:"maxTtlSeconds"`
	ClaimSchema          json.RawMessage `json:"claimSchema"`
	Revocable            bool            `json:"revocable"`
	RequireIntrospection bool            `json:"requireIntrospection"`
	MaxMintsPerMinute    int             `json:"maxMintsPerMinute"`
	Enabled              bool            `json:"enabled"`
	ServiceMinters       []string        `json:"serviceMinters"`
	SessionMinters       []string        `json:"sessionMinters"`
}

// MintedCapability is the auth service's capability mint response.
type MintedCapability struct {
	Token     string `json:"token"`
	JTI       string `json:"jti"`
	ExpiresAt int64  `json:"expiresAt"`
	Purpose   string `json:"purpose"`
	Audience  string `json:"audience"`
	Sub       string `json:"sub"`
}

// GetPurpose returns nil when the purpose does not exist.
func (c *Client) GetPurpose(ctx context.Context, name string) (*AuthPurpose, error) {
	resp, err := c.management(ctx, http.MethodGet, "/auth/api/v1/admin/capability-purposes/"+url.PathEscape(name), nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, nil
	}
	var purpose AuthPurpose
	if err := c.decode(resp, &purpose); err != nil {
		return nil, err
	}
	return &purpose, nil
}

// UpsertPurpose creates or replaces one capability purpose.
func (c *Client) UpsertPurpose(ctx context.Context, name string, input PurposeInput) error {
	resp, err := c.management(ctx, http.MethodPut, "/auth/api/v1/admin/capability-purposes/"+url.PathEscape(name), input)
	if err != nil {
		return err
	}
	return c.decode(resp, nil)
}

// SetPurposeMinters replaces the minter lists for an existing purpose.
func (c *Client) SetPurposeMinters(ctx context.Context, name string, service, session []string) error {
	if service == nil {
		service = []string{}
	}
	if session == nil {
		session = []string{}
	}
	resp, err := c.management(ctx, http.MethodPut,
		"/auth/api/v1/admin/capability-purposes/"+url.PathEscape(name)+"/minters",
		map[string][]string{"serviceMinters": service, "sessionMinters": session})
	if err != nil {
		return err
	}
	return c.decode(resp, nil)
}

// MintCapability mints one session-bound capability for a signed-in user. The
// browser session token is passed as the bearer credential; the browser never
// holds that token itself.
func (c *Client) MintCapability(
	ctx context.Context,
	sessionToken, purpose string,
	claims map[string]any,
	ttlSeconds int,
) (*MintedCapability, error) {
	if strings.TrimSpace(sessionToken) == "" {
		return nil, fmt.Errorf("mint capability: session token is required")
	}
	if strings.TrimSpace(purpose) == "" {
		return nil, fmt.Errorf("mint capability: purpose is required")
	}
	if claims == nil {
		claims = map[string]any{}
	}
	body := struct {
		Purpose    string         `json:"purpose"`
		TTLSeconds int            `json:"ttlSeconds,omitempty"`
		Claims     map[string]any `json:"claims"`
	}{Purpose: purpose, TTLSeconds: ttlSeconds, Claims: claims}
	resp, err := c.do(ctx, http.MethodPost, "/auth/api/v1/capabilities", body,
		map[string]string{"Authorization": "Bearer " + sessionToken})
	if err != nil {
		return nil, err
	}
	var minted MintedCapability
	if err := c.decode(resp, &minted); err != nil {
		return nil, err
	}
	if minted.Token == "" || minted.ExpiresAt <= 0 {
		return nil, fmt.Errorf("mint %s: auth returned an incomplete capability", purpose)
	}
	return &minted, nil
}

// SpeechPurpose is one purpose published by the speech service contract.
type SpeechPurpose struct {
	Name                 string          `json:"name"`
	Description          string          `json:"description"`
	Audience             string          `json:"audience"`
	DefaultTTLSeconds    int             `json:"defaultTtlSeconds"`
	MaxTTLSeconds        int             `json:"maxTtlSeconds"`
	ClaimSchema          json.RawMessage `json:"claimSchema"`
	Revocable            bool            `json:"revocable"`
	RequireIntrospection bool            `json:"requireIntrospection"`
	MaxMintsPerMinute    int             `json:"maxMintsPerMinute"`
}

// SpeechContract is the versioned capability contract owned by speech-server.
type SpeechContract struct {
	Version  int             `json:"version"`
	Audience string          `json:"audience"`
	Purposes []SpeechPurpose `json:"purposes"`
}

// SpeechPhraseProfile is the subset of a speech phrase profile the seed verifies.
type SpeechPhraseProfile struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// speechService is the backend-only speech management client used by seeding.
type speechService struct {
	baseURL    string
	apiToken   string
	httpClient *http.Client
}

func newSpeechService(baseURL, apiToken string) *speechService {
	return &speechService{
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiToken:   apiToken,
		httpClient: &http.Client{Timeout: requestTimeout},
	}
}

func (s *speechService) get(ctx context.Context, path string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+path, nil)
	if err != nil {
		return 0, fmt.Errorf("build speech request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if s.apiToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiToken)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("call speech %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, nil
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("decode speech response: %w", err)
	}
	return resp.StatusCode, nil
}

func (s *speechService) contract(ctx context.Context) (*SpeechContract, error) {
	var contract SpeechContract
	status, err := s.get(ctx, "/speech/api/v1/capability-contract", &contract)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("speech capability contract: HTTP %d", status)
	}
	if err := contract.validate(); err != nil {
		return nil, fmt.Errorf("speech capability contract: %w", err)
	}
	return &contract, nil
}

func (s *speechService) phraseProfile(ctx context.Context, id string) (*SpeechPhraseProfile, error) {
	var profile SpeechPhraseProfile
	status, err := s.get(ctx, "/speech/api/v1/phrase-profiles/"+url.PathEscape(id), &profile)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, nil
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("speech phrase profile %q: HTTP %d", id, status)
	}
	if profile.ID != id {
		return nil, fmt.Errorf("speech phrase profile %q: response id %q", id, profile.ID)
	}
	return &profile, nil
}

func (c *SpeechContract) validate() error {
	if c.Version != 1 {
		return fmt.Errorf("unsupported version %d", c.Version)
	}
	if strings.TrimSpace(c.Audience) == "" {
		return fmt.Errorf("audience is required")
	}
	if len(c.Purposes) == 0 {
		return fmt.Errorf("no purposes")
	}
	seen := map[string]struct{}{}
	for index := range c.Purposes {
		purpose := &c.Purposes[index]
		if !purposeNamePattern.MatchString(purpose.Name) {
			return fmt.Errorf("purpose %q has an invalid name", purpose.Name)
		}
		if _, exists := seen[purpose.Name]; exists {
			return fmt.Errorf("duplicate purpose %q", purpose.Name)
		}
		seen[purpose.Name] = struct{}{}
		if purpose.Audience != c.Audience {
			return fmt.Errorf("purpose %q audience does not match the contract", purpose.Name)
		}
		if purpose.DefaultTTLSeconds < 1 || purpose.MaxTTLSeconds < purpose.DefaultTTLSeconds {
			return fmt.Errorf("purpose %q has invalid TTL bounds", purpose.Name)
		}
		if purpose.MaxMintsPerMinute < 1 {
			return fmt.Errorf("purpose %q has an invalid mint rate", purpose.Name)
		}
		if len(purpose.ClaimSchema) == 0 {
			return fmt.Errorf("purpose %q has no claim schema", purpose.Name)
		}
		var schema map[string]any
		if err := json.Unmarshal(purpose.ClaimSchema, &schema); err != nil || schema == nil {
			return fmt.Errorf("purpose %q has an invalid claim schema", purpose.Name)
		}
	}
	return nil
}

// canonicalJSON normalizes a JSON document for semantic comparison.
func canonicalJSON(raw []byte) (string, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
