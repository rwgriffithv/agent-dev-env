package identity

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func seedClient(serverURL string) *Client {
	client := NewClient(serverURL)
	client.APIToken = "management-token"
	return client
}

func TestSeedCreatesMissingAccount(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users = map[string]*User{}
	fake.password = map[string]string{}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-new-long-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.users) != 1 {
		t.Fatalf("users = %d, want 1", len(fake.users))
	}
	if fake.password["dev@example.com"] != "a-new-long-password" {
		t.Error("password was not stored")
	}
}

func TestSeedResetsChangedPassword(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.password["dev@example.com"] = "old-password"
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-new-long-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.password["dev@example.com"] != "a-new-long-password" {
		t.Error("password was not reset")
	}
}

func TestSeedRenamesTheSingleExistingAccount(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users = map[string]*User{
		"sub-1": {Sub: "sub-1", Username: "old@example.com", Name: "Remote Dev", IsActive: true},
	}
	fake.password = map[string]string{"old@example.com": "a-long-unique-password"}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "new@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.users) != 1 {
		t.Fatalf("users = %d, want 1 (rename, not create)", len(fake.users))
	}
	if fake.users["sub-1"].Username != "new@example.com" {
		t.Errorf("username = %q, want new@example.com", fake.users["sub-1"].Username)
	}
	if fake.password["new@example.com"] != "a-long-unique-password" {
		t.Error("password did not follow the rename")
	}
}

func TestSeedRenameRevokesExistingSessions(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users = map[string]*User{
		"sub-1": {Sub: "sub-1", Username: "old@example.com", Name: "Remote Dev", IsActive: true},
	}
	fake.password = map[string]string{"old@example.com": "a-long-unique-password"}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "new@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.revokeCalls["sub-1"] != 1 {
		t.Errorf("revoke calls = %d, want 1", fake.revokeCalls["sub-1"])
	}
}

func TestSeedDoesNotRevokeWhenUsernameIsUnchanged(t *testing.T) {
	fake, server := newFakeAuthServer(t)

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-new-long-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.revokeCalls) != 0 {
		t.Errorf("revoke calls = %v, want none", fake.revokeCalls)
	}
}

func TestSeedFailsWhenRenameCannotRevoke(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users = map[string]*User{
		"sub-1": {Sub: "sub-1", Username: "old@example.com", Name: "Remote Dev", IsActive: true},
	}
	fake.password = map[string]string{"old@example.com": "a-long-unique-password"}
	fake.revokeStatus = 500
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "new@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "revoke sessions") {
		t.Fatalf("err = %v, want revoke-sessions error", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.users["sub-1"].Username != "old@example.com" {
		t.Errorf("username = %q after failed revoke; want it unchanged", fake.users["sub-1"].Username)
	}
}

func TestSeedRejectsBannedRenameWithoutMutating(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	future := time.Now().Add(time.Hour).Unix()
	fake.mu.Lock()
	fake.users = map[string]*User{
		"sub-1": {Sub: "sub-1", Username: "old@example.com", Name: "Remote Dev", IsActive: true, BannedUntil: &future},
	}
	fake.password = map[string]string{"old@example.com": "a-long-unique-password"}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "new@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "banned") {
		t.Fatalf("err = %v, want banned error", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.users["sub-1"].Username != "old@example.com" {
		t.Errorf("username = %q; a banned account must not be renamed", fake.users["sub-1"].Username)
	}
	if fake.revokeCalls["sub-1"] != 0 {
		t.Errorf("revoke calls = %d; a banned account must not be revoked by seed", fake.revokeCalls["sub-1"])
	}
}

func TestSeedRefusesAmbiguousAccounts(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users["sub-2"] = &User{Sub: "sub-2", Username: "other@example.com", Name: "Other", IsActive: true}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "new@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("err = %v, want ambiguous-accounts error", err)
	}
	for _, want := range []string{"dev@example.com", "other@example.com"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to list %q", err, want)
		}
	}
}

func TestSeedReportsTheFullAccountCountBeyondThePage(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users = map[string]*User{}
	for index := 0; index < 12; index++ {
		sub := fmt.Sprintf("sub-%02d", index)
		fake.users[sub] = &User{Sub: sub, Username: fmt.Sprintf("user%02d@example.com", index), IsActive: true}
	}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "new@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "auth has 12 accounts") {
		t.Fatalf("err = %v, want the full account count", err)
	}
	if !strings.Contains(err.Error(), "and 2 more") {
		t.Errorf("err = %v, want the page remainder to be explicit", err)
	}
}

func TestSeedKeepsTheConfiguredAccountWithAnExtra(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users["sub-2"] = &User{Sub: "sub-2", Username: "other@example.com", Name: "Other", IsActive: true}
	fake.password["other@example.com"] = "another-long-password"
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.users["sub-1"].Username != "dev@example.com" {
		t.Errorf("configured account renamed to %q", fake.users["sub-1"].Username)
	}
	if fake.users["sub-2"].Username != "other@example.com" {
		t.Errorf("extra account changed to %q", fake.users["sub-2"].Username)
	}
}

func TestSeedReactivatesInactiveAccount(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users["sub-1"].IsActive = false
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err != nil {
		t.Fatalf("SeedReconcile: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if !fake.users["sub-1"].IsActive {
		t.Error("account was not reactivated")
	}
	if fake.revokeCalls["sub-1"] != 1 {
		t.Errorf("revoke calls = %d, want 1 on reactivation", fake.revokeCalls["sub-1"])
	}
}

func TestSeedLeavesAccountInactiveWhenReactivationRevokeFails(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	fake.mu.Lock()
	fake.users["sub-1"].IsActive = false
	fake.revokeStatus = 500
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "revoke sessions") {
		t.Fatalf("err = %v, want revoke-sessions error", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.users["sub-1"].IsActive {
		t.Error("account was reactivated even though revocation failed")
	}
}

func TestSeedRejectsBannedAccount(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	future := time.Now().Add(time.Hour).Unix()
	fake.mu.Lock()
	fake.users["sub-1"].BannedUntil = &future
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "banned") {
		t.Fatalf("err = %v, want banned error", err)
	}
}

func TestSeedRejectsSoftDeletedAccount(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	deletedAt := "2026-01-01T00:00:00Z"
	fake.mu.Lock()
	fake.users = map[string]*User{}
	fake.deleted["sub-deleted"] = &User{Sub: "sub-deleted", Username: "dev@example.com", DeletedAt: &deletedAt}
	fake.mu.Unlock()

	err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
		Username: "dev@example.com",
		Password: "a-long-unique-password",
		Name:     "Remote Dev",
	}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "soft-deleted") {
		t.Fatalf("err = %v, want soft-deleted error", err)
	}
}

func TestSeedIsIdempotent(t *testing.T) {
	_, server := newFakeAuthServer(t)
	for attempt := 0; attempt < 2; attempt++ {
		err := SeedReconcile(context.Background(), seedClient(server.URL), SeedConfig{
			Username: "dev@example.com",
			Password: "a-long-unique-password",
			Name:     "Remote Dev",
		}, testLogger())
		if err != nil {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
	}
}
