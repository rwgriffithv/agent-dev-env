package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestManager(t *testing.T, serverURL, username string) *SessionManager {
	t.Helper()
	return &SessionManager{Client: NewClient(serverURL), Username: username}
}

func requestWithSession(token string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
	return request
}

func TestResolveSessionCookie(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	recorder := httptest.NewRecorder()

	session, err := manager.Resolve(context.Background(), recorder, requestWithSession("session-1"), "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if session.User.Username != "dev@example.com" {
		t.Errorf("username = %q", session.User.Username)
	}
	if session.Token != "session-1" {
		t.Errorf("session token not carried through")
	}
}

func TestResolveRejectsRevokedSession(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	recorder := httptest.NewRecorder()

	_, err := manager.Resolve(context.Background(), recorder, requestWithSession("revoked"), "")
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want ErrUnauthenticated", err)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != SessionCookie || cookies[0].MaxAge >= 0 {
		t.Fatalf("session cookie was not cleared: %+v", cookies)
	}
}

func TestResolveRejectsWrongAccount(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "someone-else@example.com")
	recorder := httptest.NewRecorder()

	_, err := manager.Resolve(context.Background(), recorder, requestWithSession("session-1"), "")
	if !errors.Is(err, ErrWrongAccount) {
		t.Fatalf("err = %v, want ErrWrongAccount", err)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != SessionCookie || cookies[0].MaxAge >= 0 {
		t.Fatalf("session cookie was not cleared: %+v", cookies)
	}
}

func TestResolveWithoutSessionCookieIsUnauthenticated(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	recorder := httptest.NewRecorder()

	_, err := manager.Resolve(context.Background(), recorder, httptest.NewRequest(http.MethodGet, "/", nil), "")
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want ErrUnauthenticated", err)
	}
}

func TestEstablishWritesOneHostCookie(t *testing.T) {
	manager := &SessionManager{}
	recorder := httptest.NewRecorder()
	result := &LoginResult{
		SessionToken: "session-1",
		Session:      SessionInfo{AbsoluteExpiresAt: time.Now().Unix() + 3600},
	}
	manager.Establish(recorder, result)

	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != SessionCookie || cookie.Value != "session-1" {
		t.Fatalf("unexpected cookie: %+v", cookie)
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatalf("unexpected cookie attributes: %+v", cookie)
	}
	if cookie.MaxAge < 3500 || cookie.MaxAge > 3600 {
		t.Fatalf("max age = %d, want about 3600", cookie.MaxAge)
	}
}

func TestClearWritesExpiredHostCookie(t *testing.T) {
	manager := &SessionManager{}
	recorder := httptest.NewRecorder()
	manager.Clear(recorder)

	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != SessionCookie || cookies[0].MaxAge >= 0 {
		t.Fatalf("unexpected clear cookies: %+v", cookies)
	}
}

func TestRevalidate(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")

	if err := manager.Revalidate(context.Background(), &Session{Token: "session-1"}, ""); err != nil {
		t.Fatalf("Revalidate valid session: %v", err)
	}
	if err := manager.Revalidate(context.Background(), &Session{Token: "revoked"}, ""); !IsUnauthorized(err) {
		t.Fatalf("Revalidate revoked session = %v, want unauthorized", err)
	}
}

func TestRevalidateRejectsWrongAccount(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "someone-else@example.com")

	if err := manager.Revalidate(context.Background(), &Session{Token: "session-1"}, ""); !errors.Is(err, ErrWrongAccount) {
		t.Fatalf("err = %v, want ErrWrongAccount", err)
	}
}

func TestAllowedIsCaseInsensitive(t *testing.T) {
	manager := &SessionManager{Username: "Dev@Example.com"}
	if !manager.Allowed(User{Username: "dev@example.com", IsActive: true}) {
		t.Fatal("expected case-insensitive match")
	}
	if manager.Allowed(User{Username: "other@example.com", IsActive: true}) {
		t.Fatal("unexpected match")
	}
}

func TestAllowedRejectsUnusableAccounts(t *testing.T) {
	manager := &SessionManager{Username: "dev@example.com"}
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()
	deleted := "2026-12-01T00:00:00Z"
	cases := []struct {
		name string
		user User
		want bool
	}{
		{"active", User{Username: "dev@example.com", IsActive: true}, true},
		{"inactive", User{Username: "dev@example.com"}, false},
		{"banned", User{Username: "dev@example.com", IsActive: true, BannedUntil: &future}, false},
		{"former ban", User{Username: "dev@example.com", IsActive: true, BannedUntil: &past}, true},
		{"deleted", User{Username: "dev@example.com", IsActive: true, DeletedAt: &deleted}, false},
	}
	for _, testCase := range cases {
		if got := manager.Allowed(testCase.user); got != testCase.want {
			t.Errorf("%s: Allowed = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

func TestCSRFVerify(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/login", nil)
	token := (CSRF{}).Token(recorder, request)
	if token == "" {
		t.Fatal("empty csrf token")
	}
	cookie := recorder.Result().Cookies()
	if len(cookie) != 1 || cookie[0].Name != CSRFCookie || cookie[0].HttpOnly {
		t.Fatalf("unexpected csrf cookie: %+v", cookie)
	}

	form := url.Values{"csrf_token": {token}}
	submit := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	submit.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	submit.AddCookie(cookie[0])
	if err := (CSRF{}).Verify(submit); err != nil {
		t.Fatalf("Verify: %v", err)
	}

	submit.Form.Set("csrf_token", "wrong")
	if err := (CSRF{}).Verify(submit); err == nil {
		t.Fatal("expected mismatch error")
	}
}

func TestCSRFRejectsMissingCookie(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/login", nil)
	request.Header.Set("X-CSRF-Token", "anything")
	if err := (CSRF{}).Verify(request); err == nil {
		t.Fatal("expected missing cookie error")
	}
}
