package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestManager(t *testing.T, serverURL, username string) *SessionManager {
	t.Helper()
	return &SessionManager{
		Client:   NewClient(serverURL),
		Username: username,
		Cookies:  CookieOptions{AccessTTLSeconds: 3600, RefreshTTLSeconds: 7200},
	}
}

func requestWithCookies(values map[string]string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	for name, value := range values {
		request.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	return request
}

func TestResolveAccessToken(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	recorder := httptest.NewRecorder()

	session, err := manager.Resolve(context.Background(), recorder, requestWithCookies(map[string]string{
		AccessCookie:  "access-1",
		RefreshCookie: "refresh-1",
	}), "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if session.User.Username != "dev@example.com" {
		t.Errorf("username = %q", session.User.Username)
	}
	if session.AccessToken != "access-1" {
		t.Errorf("access token not carried through")
	}
}

func TestResolveRefreshesExpiredAccessToken(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	recorder := httptest.NewRecorder()

	session, err := manager.Resolve(context.Background(), recorder, requestWithCookies(map[string]string{
		AccessCookie:  "expired",
		RefreshCookie: "refresh-1",
	}), "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if session.AccessToken == "expired" || session.AccessToken == "" {
		t.Errorf("access token was not refreshed: %q", session.AccessToken)
	}
	if session.RefreshToken == "refresh-1" {
		t.Errorf("refresh token was not rotated")
	}
	cookies := recorder.Result().Cookies()
	names := map[string]bool{}
	for _, cookie := range cookies {
		names[cookie.Name] = true
		if !cookie.HttpOnly {
			t.Errorf("%s must be HttpOnly", cookie.Name)
		}
	}
	if !names[AccessCookie] || !names[RefreshCookie] {
		t.Errorf("refreshed cookies were not set: %v", names)
	}
}

func TestResolveConcurrentRefreshRotatesOnce(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")

	const callers = 8
	sessions := make([]*Session, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wait sync.WaitGroup
	for index := 0; index < callers; index++ {
		wait.Add(1)
		go func(slot int) {
			defer wait.Done()
			<-start
			recorder := httptest.NewRecorder()
			sessions[slot], errs[slot] = manager.Resolve(context.Background(), recorder, requestWithCookies(map[string]string{
				AccessCookie:  "expired",
				RefreshCookie: "refresh-1",
			}), "")
		}(index)
	}
	close(start)
	wait.Wait()

	first := ""
	for index := 0; index < callers; index++ {
		if errs[index] != nil {
			t.Fatalf("caller %d: %v", index, errs[index])
		}
		if sessions[index].RefreshToken == "refresh-1" {
			t.Fatalf("caller %d reused the old refresh token", index)
		}
		if first == "" {
			first = sessions[index].RefreshToken
		} else if sessions[index].RefreshToken != first {
			t.Fatalf("callers received different refresh tokens: %q and %q", first, sessions[index].RefreshToken)
		}
	}

	fake.mu.Lock()
	rotations := fake.nextID
	fake.mu.Unlock()
	if rotations != 1 {
		t.Fatalf("auth rotated %d times, want 1", rotations)
	}
}

func TestRefreshCacheSurvivesSlowRotation(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	manager.refreshTTL = 200 * time.Millisecond
	fake.refreshDelay = 300 * time.Millisecond

	request := func() *http.Request {
		return requestWithCookies(map[string]string{
			AccessCookie:  "expired",
			RefreshCookie: "refresh-1",
		})
	}

	if _, err := manager.Resolve(context.Background(), httptest.NewRecorder(), request(), ""); err != nil {
		t.Fatalf("slow Resolve: %v", err)
	}
	// The first refresh took longer than the TTL. The cache must still serve
	// the second caller, or it replays refresh-1 and auth revokes the family.
	if _, err := manager.Resolve(context.Background(), httptest.NewRecorder(), request(), ""); err != nil {
		t.Fatalf("cached Resolve after slow refresh: %v", err)
	}

	fake.mu.Lock()
	rotations := fake.nextID
	fake.mu.Unlock()
	if rotations != 1 {
		t.Fatalf("auth rotated %d times, want 1", rotations)
	}
}

func TestForgetDropsCachedRotation(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	request := func() *http.Request {
		return requestWithCookies(map[string]string{
			AccessCookie:  "expired",
			RefreshCookie: "refresh-1",
		})
	}

	if _, err := manager.Resolve(context.Background(), httptest.NewRecorder(), request(), ""); err != nil {
		t.Fatalf("first Resolve: %v", err)
	}
	// The first refresh rotated refresh-1; a second request that still holds
	// the old token would normally be served from the cache.
	if _, err := manager.Resolve(context.Background(), httptest.NewRecorder(), request(), ""); err != nil {
		t.Fatalf("cached Resolve: %v", err)
	}

	manager.Forget("refresh-1")
	if _, err := manager.Resolve(context.Background(), httptest.NewRecorder(), request(), ""); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("after Forget err = %v, want ErrUnauthenticated", err)
	}
}

func TestForgetDuringRefreshDiscardsResult(t *testing.T) {
	fake, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	fake.refreshDelay = 100 * time.Millisecond

	done := make(chan error, 1)
	go func() {
		_, err := manager.Resolve(context.Background(), httptest.NewRecorder(), requestWithCookies(map[string]string{
			AccessCookie:  "expired",
			RefreshCookie: "refresh-1",
		}), "")
		done <- err
	}()

	// Wait until the refresh is in flight, then revoke it as logout would.
	deadline := time.Now().Add(2 * time.Second)
	for {
		manager.refreshMu.Lock()
		inflight := manager.refreshCalls["refresh-1"] != nil
		manager.refreshMu.Unlock()
		if inflight {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh did not start")
		}
		time.Sleep(time.Millisecond)
	}
	manager.Forget("refresh-1")

	if err := <-done; !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("in-flight refresh err = %v, want ErrUnauthenticated", err)
	}
	// The discarded rotation must not be served from the cache.
	if _, err := manager.Resolve(context.Background(), httptest.NewRecorder(), requestWithCookies(map[string]string{
		AccessCookie:  "expired",
		RefreshCookie: "refresh-1",
	}), ""); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("resolve after forgotten refresh err = %v, want ErrUnauthenticated", err)
	}
}

func TestResolveRejectsWrongAccount(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "someone-else@example.com")
	recorder := httptest.NewRecorder()

	_, err := manager.Resolve(context.Background(), recorder, requestWithCookies(map[string]string{
		AccessCookie: "access-1",
	}), "")
	if !errors.Is(err, ErrWrongAccount) {
		t.Fatalf("err = %v, want ErrWrongAccount", err)
	}
}

func TestRevalidate(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")

	if err := manager.Revalidate(context.Background(), &Session{AccessToken: "access-1"}, ""); err != nil {
		t.Fatalf("Revalidate valid session: %v", err)
	}
	if err := manager.Revalidate(context.Background(), &Session{AccessToken: "revoked"}, ""); !IsUnauthorized(err) {
		t.Fatalf("Revalidate revoked token = %v, want unauthorized", err)
	}
}

func TestRevalidateRejectsWrongAccount(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "someone-else@example.com")

	if err := manager.Revalidate(context.Background(), &Session{AccessToken: "access-1"}, ""); !errors.Is(err, ErrWrongAccount) {
		t.Fatalf("err = %v, want ErrWrongAccount", err)
	}
}

func TestResolveWithoutRefreshTokenIsUnauthenticated(t *testing.T) {
	_, server := newFakeAuthServer(t)
	manager := newTestManager(t, server.URL, "dev@example.com")
	recorder := httptest.NewRecorder()

	_, err := manager.Resolve(context.Background(), recorder, requestWithCookies(map[string]string{
		AccessCookie: "expired",
	}), "")
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want ErrUnauthenticated", err)
	}
}

func TestAllowedIsCaseInsensitive(t *testing.T) {
	manager := &SessionManager{Username: "Dev@Example.com"}
	if !manager.Allowed(User{Username: "dev@example.com"}) {
		t.Fatal("expected case-insensitive match")
	}
	if manager.Allowed(User{Username: "other@example.com"}) {
		t.Fatal("unexpected match")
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
