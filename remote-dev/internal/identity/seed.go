package identity

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// SeedConfig is the narrow set of values the one-shot seed needs.
type SeedConfig struct {
	Username string
	Password string
	Name     string
	ClientID string

	// Speech is configured when the deployment includes speech-server. The
	// seed registers the speech-owned capability purposes and verifies the
	// configured interrupt phrase profile; it never leaves the purposes to runtime drift.
	SpeechURL              string
	SpeechAPIToken         string
	SpeechInterruptProfile string
}

func clientDrift(existing ClientRecord, name, audience string) []string {
	drift := []string{}
	if existing.Name != name {
		drift = append(drift, fmt.Sprintf("name is %q", existing.Name))
	}
	if existing.Kind != "first_party" {
		drift = append(drift, fmt.Sprintf("kind is %q", existing.Kind))
	}
	if !existing.Enabled {
		drift = append(drift, "client is disabled")
	}
	if len(existing.Audiences) != 1 || existing.Audiences[0] != audience {
		drift = append(drift, fmt.Sprintf("audiences are %v", existing.Audiences))
	}
	if len(existing.Scopes) > 0 {
		drift = append(drift, "scopes are configured")
	}
	return drift
}

// SeedReconcile registers the first-party client and creates or reconciles the
// single remote-dev account. It is deliberately not a general account manager:
// it refuses to launder a deliberate ban or soft-delete, and it only touches
// the configured username.
func SeedReconcile(ctx context.Context, client *Client, cfg SeedConfig, logger *slog.Logger) error {
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		clientID = "remote-dev"
	}
	// Login rejects an unregistered client, so a fresh auth database needs
	// this before the account can sign in. If the client already exists, the
	// operator owns it: do not re-enable it or rewrite audiences/scopes.
	existing, err := client.GetClient(ctx, clientID)
	if err != nil {
		return fmt.Errorf("read first-party client %q: %w", clientID, err)
	}
	if existing == nil {
		if err := client.UpsertClient(ctx, clientID, ClientInput{
			Name:      cfg.Name,
			Kind:      "first_party",
			Enabled:   true,
			Audiences: []string{clientID},
			Scopes:    map[string][]string{},
		}); err != nil {
			return fmt.Errorf("register first-party client %q: %w", clientID, err)
		}
		logger.Info("registered remote-dev auth client", "client", clientID)
	} else if drift := clientDrift(*existing, cfg.Name, clientID); len(drift) > 0 {
		logger.Warn("leaving operator-managed auth client unchanged",
			"client", clientID, "differences", strings.Join(drift, "; "))
	}

	if err := seedSpeechCapabilities(ctx, client, cfg, clientID, logger); err != nil {
		return err
	}

	active, _, err := client.ListUsers(ctx, cfg.Username, false)
	if err != nil {
		return fmt.Errorf("list active users: %w", err)
	}
	tombstones, _, err := client.ListUsers(ctx, cfg.Username, true)
	if err != nil {
		return fmt.Errorf("list deleted users: %w", err)
	}

	if user := findUser(tombstones, cfg.Username); user != nil {
		return fmt.Errorf("account %q is soft-deleted; restore or purge it deliberately before seeding", cfg.Username)
	}

	user := findUser(active, cfg.Username)
	if user == nil {
		// The deployment owns exactly one account. A new username means a
		// rename, not a second account: creating one would leave the old
		// credential valid and the new sub without its role assignments.
		all, total, err := client.ListUsers(ctx, "", false)
		if err != nil {
			return fmt.Errorf("list accounts: %w", err)
		}
		switch total {
		case 0:
			created, err := client.CreateUser(ctx, cfg.Username, cfg.Name, cfg.Password)
			if err != nil {
				return fmt.Errorf("create account: %w", err)
			}
			logger.Info("created remote-dev account", "username", created.Username)
			return nil
		case 1:
			if err := bannedError(&all[0]); err != nil {
				return err
			}
			// Revoke before the rename: a rename keeps the same sub, so if
			// revocation failed after it, the next seed would see the new
			// username already in place and never retry. Leaving the old
			// session alive would let the previous browser continue.
			if err := client.RevokeSessions(ctx, all[0].Sub); err != nil {
				return fmt.Errorf("revoke sessions before renaming account %q: %w", all[0].Username, err)
			}
			renamed, err := client.RenameUser(ctx, all[0].Sub, cfg.Username)
			if err != nil {
				return fmt.Errorf("rename account %q: %w", all[0].Username, err)
			}
			logger.Info("renamed remote-dev account; existing sessions were revoked", "from", all[0].Username, "to", renamed.Username)
			user = renamed
		default:
			return fmt.Errorf("auth has %d accounts (%s); remote-dev seeds exactly one. Soft-delete or purge the extra account deliberately, then rerun", total, describeUsers(all, total))
		}
	} else {
		// An extra account can be left behind by an older seed that created a
		// new account on a username change. It cannot sign in because the app
		// only accepts the configured username, but surface it for deliberate
		// cleanup rather than hiding it.
		all, total, listErr := client.ListUsers(ctx, "", false)
		if listErr == nil && total > 1 {
			logger.Warn("auth has multiple accounts; the app only accepts the configured username", "accounts", total, "sample", describeUsers(all, total))
		}
	}

	if err := bannedError(user); err != nil {
		return err
	}

	if !user.IsActive {
		// Deactivation already revoked every session server-side, so
		// reactivation does not revive an old credential.
		if err := client.SetUserActive(ctx, user.Sub, true); err != nil {
			return fmt.Errorf("reactivate account: %w", err)
		}
		logger.Info("reactivated remote-dev account", "username", user.Username)
	}

	changed, err := client.ResetPassword(ctx, user.Sub, cfg.Password)
	if err != nil {
		return fmt.Errorf("reset account password: %w", err)
	}
	if changed {
		logger.Info("updated remote-dev password; existing sessions were revoked", "username", user.Username)
	} else {
		logger.Info("remote-dev password already current", "username", user.Username)
	}
	return nil
}

func bannedError(user *User) error {
	if user.BannedUntil == nil || *user.BannedUntil <= time.Now().Unix() {
		return nil
	}
	until := time.Unix(*user.BannedUntil, 0).UTC().Format(time.RFC3339)
	return fmt.Errorf("account %q is banned until %s; unban it deliberately before seeding", user.Username, until)
}

func describeUsers(users []User, total int) string {
	labels := make([]string, 0, len(users))
	for _, user := range users {
		labels = append(labels, fmt.Sprintf("%s (%s)", user.Username, user.Sub))
	}
	description := strings.Join(labels, ", ")
	if total > len(users) {
		description += fmt.Sprintf(", and %d more", total-len(users))
	}
	return description
}

func findUser(users []User, username string) *User {
	for index := range users {
		if strings.EqualFold(strings.TrimSpace(users[index].Username), strings.TrimSpace(username)) {
			return &users[index]
		}
	}
	return nil
}

func seedSpeechCapabilities(
	ctx context.Context,
	client *Client,
	cfg SeedConfig,
	clientID string,
	logger *slog.Logger,
) error {
	speechURL := strings.TrimSpace(cfg.SpeechURL)
	if speechURL == "" {
		return nil
	}
	if strings.TrimSpace(cfg.SpeechAPIToken) == "" {
		return fmt.Errorf("speech API token is required when REMOTE_DEV_SPEECH_URL is set")
	}
	speech := newSpeechService(speechURL, cfg.SpeechAPIToken)
	contract, err := speech.contract(ctx)
	if err != nil {
		return fmt.Errorf("read speech capability contract: %w", err)
	}

	profileID := strings.TrimSpace(cfg.SpeechInterruptProfile)
	if profileID == "" {
		profileID = "interrupt"
	}
	profile, err := speech.phraseProfile(ctx, profileID)
	if err != nil {
		return fmt.Errorf("verify speech phrase profile: %w", err)
	}
	if profile == nil {
		return fmt.Errorf("speech phrase profile %q does not exist; create it before seeding remote-dev", profileID)
	}
	if !profile.Enabled {
		return fmt.Errorf("speech phrase profile %q is disabled; enable it before seeding remote-dev", profileID)
	}

	created, updated := 0, 0
	for _, purpose := range contract.Purposes {
		existing, err := client.GetPurpose(ctx, purpose.Name)
		if err != nil {
			return fmt.Errorf("read auth capability purpose %q: %w", purpose.Name, err)
		}
		if existing == nil {
			input := purposeInput(purpose)
			input.SessionMinters = []string{clientID}
			if err := client.UpsertPurpose(ctx, purpose.Name, input); err != nil {
				return fmt.Errorf("register auth capability purpose %q: %w", purpose.Name, err)
			}
			created++
			continue
		}
		if drift := purposeDrift(*existing, purpose); len(drift) > 0 {
			return fmt.Errorf("auth capability purpose %q has speech-owned drift: %s",
				purpose.Name, strings.Join(drift, "; "))
		}
		service := unionMinters(nil, existing.ServiceMinters...)
		session := unionMinters(existing.SessionMinters, clientID)
		if !sameStrings(service, existing.ServiceMinters) || !sameStrings(session, existing.SessionMinters) {
			if err := client.SetPurposeMinters(ctx, purpose.Name, service, session); err != nil {
				return fmt.Errorf("update auth capability purpose %q minters: %w", purpose.Name, err)
			}
			updated++
		}
	}

	// Read back every purpose so a partial write cannot pass silently.
	for _, purpose := range contract.Purposes {
		existing, err := client.GetPurpose(ctx, purpose.Name)
		if err != nil {
			return fmt.Errorf("verify auth capability purpose %q: %w", purpose.Name, err)
		}
		if existing == nil {
			return fmt.Errorf("auth capability purpose %q disappeared after seeding", purpose.Name)
		}
		if drift := purposeDrift(*existing, purpose); len(drift) > 0 {
			return fmt.Errorf("auth capability purpose %q still has drift after seeding: %s",
				purpose.Name, strings.Join(drift, "; "))
		}
		if !containsString(existing.SessionMinters, clientID) {
			return fmt.Errorf("auth capability purpose %q is missing the %q session minter", purpose.Name, clientID)
		}
	}
	logger.Info("reconciled speech capability purposes",
		"purposes", len(contract.Purposes), "created", created, "updated", updated, "profile", profileID)
	return nil
}

func purposeInput(purpose SpeechPurpose) PurposeInput {
	return PurposeInput{
		Audience:             purpose.Audience,
		Description:          purpose.Description,
		DefaultTTLSeconds:    purpose.DefaultTTLSeconds,
		MaxTTLSeconds:        purpose.MaxTTLSeconds,
		ClaimSchema:          purpose.ClaimSchema,
		Revocable:            purpose.Revocable,
		RequireIntrospection: purpose.RequireIntrospection,
		MaxMintsPerMinute:    purpose.MaxMintsPerMinute,
		Enabled:              true,
		ServiceMinters:       []string{},
		SessionMinters:       []string{},
	}
}

func purposeDrift(existing AuthPurpose, purpose SpeechPurpose) []string {
	drift := []string{}
	if existing.Audience != purpose.Audience {
		drift = append(drift, fmt.Sprintf("audience is %q", existing.Audience))
	}
	if existing.Description != purpose.Description {
		drift = append(drift, "description differs")
	}
	if existing.DefaultTTLSeconds != purpose.DefaultTTLSeconds {
		drift = append(drift, fmt.Sprintf("default TTL is %d", existing.DefaultTTLSeconds))
	}
	if existing.MaxTTLSeconds != purpose.MaxTTLSeconds {
		drift = append(drift, fmt.Sprintf("max TTL is %d", existing.MaxTTLSeconds))
	}
	if existing.Revocable != purpose.Revocable {
		drift = append(drift, "revocable differs")
	}
	if existing.RequireIntrospection != purpose.RequireIntrospection {
		drift = append(drift, "requireIntrospection differs")
	}
	if existing.MaxMintsPerMinute != purpose.MaxMintsPerMinute {
		drift = append(drift, fmt.Sprintf("mint rate is %d", existing.MaxMintsPerMinute))
	}
	if !existing.Enabled {
		drift = append(drift, "purpose is disabled")
	}
	want, err := canonicalJSON(purpose.ClaimSchema)
	if err != nil {
		drift = append(drift, "contract claim schema is not valid JSON")
	} else {
		got, err := canonicalJSON([]byte(existing.ClaimSchema))
		if err != nil || got != want {
			drift = append(drift, "claim schema differs")
		}
	}
	return drift
}

func unionMinters(existing []string, additions ...string) []string {
	seen := make(map[string]struct{}, len(existing)+len(additions))
	for _, value := range existing {
		seen[value] = struct{}{}
	}
	for _, value := range additions {
		seen[value] = struct{}{}
	}
	union := make([]string, 0, len(seen))
	for value := range seen {
		union = append(union, value)
	}
	sort.Strings(union)
	return union
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// WaitForAuth polls auth /healthz until it succeeds or the timeout elapses.
// Compose already orders the seed after auth's healthcheck; this is a
// defence against a stale health state after a restart.
func WaitForAuth(ctx context.Context, client *Client, timeout time.Duration, logger *slog.Logger) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		if err := client.Health(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("auth healthcheck did not pass within %s: %w", timeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
