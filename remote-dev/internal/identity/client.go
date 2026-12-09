// Package identity is the server-side adapter for the shared auth service.
// The browser never talks to auth directly and never stores an auth token in
// JavaScript-readable storage.
package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponseBytes = 64 * 1024
	requestTimeout   = 15 * time.Second
)

// User is the subset of the auth identity record this service uses.
type User struct {
	Sub         string  `json:"sub"`
	Username    string  `json:"username"`
	Name        string  `json:"name"`
	IsActive    bool    `json:"isActive"`
	BannedUntil *int64  `json:"bannedUntil,omitempty"`
	BanReason   *string `json:"banReason,omitempty"`
	DeletedAt   *string `json:"deletedAt,omitempty"`
}

// Tokens is the auth token-pair response.
type Tokens struct {
	AccessToken      string `json:"accessToken"`
	AccessExpiresAt  int64  `json:"accessExpiresAt"`
	RefreshToken     string `json:"refreshToken"`
	RefreshExpiresAt int64  `json:"refreshExpiresAt"`
	User             User   `json:"user"`
}

// AuthConfig is the non-secret runtime policy published by auth /config.
type AuthConfig struct {
	PasswordMinLength int `json:"passwordMinLength"`
	AccessTTLSeconds  int `json:"accessTtlSeconds"`
	RefreshTTLSeconds int `json:"refreshTtlSeconds"`
	TokenTTLSeconds   int `json:"tokenTtlSeconds"`
}

// APIError is a structured error returned by the auth service.
type APIError struct {
	Status      int
	Code        string
	BannedUntil *int64
	RetryAfter  int
}

func (e *APIError) Error() string {
	if e.Status == 0 {
		return e.Code
	}
	return fmt.Sprintf("auth %d: %s", e.Status, e.Code)
}

// IsUnauthorized reports an expired or revoked credential.
func IsUnauthorized(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized
}

// Client calls the internal auth API. It never logs request bodies or tokens.
type Client struct {
	BaseURL    string
	APIToken   string
	HTTPClient *http.Client
}

// NewClient returns a client with a bounded timeout.
func NewClient(baseURL string) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		HTTPClient: &http.Client{Timeout: requestTimeout},
	}
}

func (c *Client) do(ctx context.Context, method, path string, body any, headers map[string]string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode %s request: %w", path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		if value != "" {
			req.Header.Set(key, value)
		}
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call auth %s: %w", path, err)
	}
	return resp, nil
}

func (c *Client) decode(resp *http.Response, out any) error {
	defer func() { _ = resp.Body.Close() }()
	limited := io.LimitReader(resp.Body, maxResponseBytes)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(limited).Decode(out); err != nil {
			return fmt.Errorf("decode auth response: %w", err)
		}
		return nil
	}
	apiErr := &APIError{Status: resp.StatusCode, Code: "request_failed"}
	var payload struct {
		Error       string `json:"error"`
		BannedUntil *int64 `json:"bannedUntil"`
	}
	if err := json.NewDecoder(limited).Decode(&payload); err == nil && payload.Error != "" {
		apiErr.Code = payload.Error
		apiErr.BannedUntil = payload.BannedUntil
	}
	if retry := resp.Header.Get("Retry-After"); retry != "" {
		if seconds, err := strconv.Atoi(retry); err == nil {
			apiErr.RetryAfter = seconds
		}
	}
	return apiErr
}

func ipHeader(clientIP string) map[string]string {
	if clientIP == "" {
		return nil
	}
	return map[string]string{"X-Client-IP": clientIP}
}

// Login authenticates the configured account.
func (c *Client) Login(ctx context.Context, identifier, password, clientIP string) (*Tokens, error) {
	resp, err := c.do(ctx, http.MethodPost, "/auth/api/v1/login", map[string]string{
		"identifier": identifier,
		"password":   password,
	}, ipHeader(clientIP))
	if err != nil {
		return nil, err
	}
	var tokens Tokens
	if err := c.decode(resp, &tokens); err != nil {
		return nil, err
	}
	return &tokens, nil
}

// Refresh rotates a refresh token. The auth service revokes the family when a
// rotated-away token is replayed.
func (c *Client) Refresh(ctx context.Context, refreshToken, clientIP string) (*Tokens, error) {
	resp, err := c.do(ctx, http.MethodPost, "/auth/api/v1/refresh", map[string]string{
		"refreshToken": refreshToken,
	}, ipHeader(clientIP))
	if err != nil {
		return nil, err
	}
	var tokens Tokens
	if err := c.decode(resp, &tokens); err != nil {
		return nil, err
	}
	return &tokens, nil
}

// Logout revokes the refresh-token family.
func (c *Client) Logout(ctx context.Context, refreshToken, clientIP string) error {
	resp, err := c.do(ctx, http.MethodPost, "/auth/api/v1/logout", map[string]string{
		"refreshToken": refreshToken,
	}, ipHeader(clientIP))
	if err != nil {
		return err
	}
	return c.decode(resp, nil)
}

// Me resolves an access token to the current identity.
func (c *Client) Me(ctx context.Context, accessToken, clientIP string) (*User, error) {
	headers := ipHeader(clientIP)
	if headers == nil {
		headers = map[string]string{}
	}
	headers["Authorization"] = "Bearer " + accessToken
	resp, err := c.do(ctx, http.MethodGet, "/auth/api/v1/me", nil, headers)
	if err != nil {
		return nil, err
	}
	var payload struct {
		User User `json:"user"`
	}
	if err := c.decode(resp, &payload); err != nil {
		return nil, err
	}
	return &payload.User, nil
}

// Config reads the public auth policy (TTLs and password minimum).
func (c *Client) Config(ctx context.Context) (*AuthConfig, error) {
	resp, err := c.do(ctx, http.MethodGet, "/auth/api/v1/config", nil, nil)
	if err != nil {
		return nil, err
	}
	var cfg AuthConfig
	if err := c.decode(resp, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Health probes /healthz.
func (c *Client) Health(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodGet, "/healthz", nil, nil)
	if err != nil {
		return err
	}
	return c.decode(resp, nil)
}

func (c *Client) management(ctx context.Context, method, path string, body any) (*http.Response, error) {
	if c.APIToken == "" {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "api_token_not_configured"}
	}
	return c.do(ctx, method, path, body, map[string]string{"Authorization": "Bearer " + c.APIToken})
}

// ListUsers lists a page of accounts filtered by username. deleted selects
// tombstones. The returned total is the full match count, which can exceed the
// page size; callers that need an exact count must use it instead of len(items).
func (c *Client) ListUsers(ctx context.Context, username string, deleted bool) ([]User, int, error) {
	path := "/auth/api/v1/users?username=" + url.QueryEscape(username) + "&limit=10"
	if deleted {
		path += "&deleted=true"
	}
	resp, err := c.management(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, 0, err
	}
	var payload struct {
		Items []User `json:"items"`
		Total int    `json:"total"`
	}
	if err := c.decode(resp, &payload); err != nil {
		return nil, 0, err
	}
	return payload.Items, payload.Total, nil
}

// CreateUser creates the seeded account.
func (c *Client) CreateUser(ctx context.Context, username, name, password string) (*User, error) {
	resp, err := c.management(ctx, http.MethodPost, "/auth/api/v1/users", map[string]string{
		"username": username,
		"name":     name,
		"password": password,
	})
	if err != nil {
		return nil, err
	}
	var user User
	if err := c.decode(resp, &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// RenameUser changes the account username while keeping its sub (and any role
// assignments keyed by sub in downstream applications).
func (c *Client) RenameUser(ctx context.Context, sub, username string) (*User, error) {
	resp, err := c.management(ctx, http.MethodPatch, "/auth/api/v1/users/"+url.PathEscape(sub), map[string]string{
		"username": username,
	})
	if err != nil {
		return nil, err
	}
	var user User
	if err := c.decode(resp, &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// RevokeTokens bumps the account's token version and revokes its refresh-token
// families, ending every existing session. It is used after a rename so a
// still-valid browser cookie cannot continue the old session.
func (c *Client) RevokeTokens(ctx context.Context, sub string) error {
	resp, err := c.management(ctx, http.MethodPost, "/auth/api/v1/users/"+url.PathEscape(sub)+"/revoke-tokens", nil)
	if err != nil {
		return err
	}
	return c.decode(resp, nil)
}

// SetUserActive reconciles the account's active flag.
func (c *Client) SetUserActive(ctx context.Context, sub string, active bool) error {
	resp, err := c.management(ctx, http.MethodPatch, "/auth/api/v1/users/"+url.PathEscape(sub), map[string]bool{
		"isActive": active,
	})
	if err != nil {
		return err
	}
	return c.decode(resp, nil)
}

// ResetPassword sets the account password. The auth service is idempotent and
// reports whether the value actually changed.
func (c *Client) ResetPassword(ctx context.Context, sub, password string) (bool, error) {
	resp, err := c.management(ctx, http.MethodPost, "/auth/api/v1/users/"+url.PathEscape(sub)+"/password", map[string]string{
		"password": password,
	})
	if err != nil {
		return false, err
	}
	var payload struct {
		Success bool `json:"success"`
		Changed bool `json:"changed"`
	}
	if err := c.decode(resp, &payload); err != nil {
		return false, err
	}
	return payload.Changed, nil
}
