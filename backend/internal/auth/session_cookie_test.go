package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type cookieSessionServer struct {
	t   *testing.T
	mux *http.ServeMux
}

func newCookieSessionServer(t *testing.T) *cookieSessionServer {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(newStubStore(), NewJWT("test-secret"), testAuthConfig()).Register(mux)
	return &cookieSessionServer{t: t, mux: mux}
}

func (s *cookieSessionServer) do(method, path, body string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	s.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr = "192.0.2.7:4000"
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, request)
	return recorder
}

func (s *cookieSessionServer) signUp(headers map[string]string) *httptest.ResponseRecorder {
	s.t.Helper()
	recorder := s.do(http.MethodPost, "/api/v1/auth/sign-up",
		`{"fullName":"Ada Lovelace","email":"ada@example.com","password":"Sup3rStrong!"}`, headers)
	if recorder.Code != http.StatusCreated {
		s.t.Fatalf("sign-up: status %d: %s", recorder.Code, recorder.Body)
	}
	return recorder
}

func cookieNamed(recorder *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestACookieSessionKeepsItsTokensOutOfTheBody(t *testing.T) {
	t.Parallel()
	server := newCookieSessionServer(t)

	recorder := server.signUp(map[string]string{sessionModeHeader: sessionModeCookie})

	var body authResponse
	if err := json.NewDecoder(recorder.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Token != "" || body.RefreshToken != "" {
		t.Fatalf("the body carries a token: %+v", body)
	}
	session := cookieNamed(recorder, SessionCookieName)
	if session == nil || session.Value == "" {
		t.Fatal("no session cookie")
	}
	if !session.HttpOnly || session.SameSite != http.SameSiteStrictMode || session.Path != "/" {
		t.Errorf("session cookie is not HttpOnly, SameSite=Strict, Path=/: %+v", session)
	}
	refresh := cookieNamed(recorder, RefreshCookieName)
	if refresh == nil || !refresh.HttpOnly || refresh.Path != refreshCookiePath {
		t.Errorf("refresh cookie is missing, not HttpOnly, or reaches more than the refresh route: %+v", refresh)
	}
}

func TestAClientThatDoesNotAskForCookiesStillGetsItsToken(t *testing.T) {
	t.Parallel()
	server := newCookieSessionServer(t)

	recorder := server.signUp(nil)

	var body authResponse
	if err := json.NewDecoder(recorder.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Token == "" || body.RefreshToken == "" {
		t.Fatalf("the command line needs the tokens in the body: %+v", body)
	}
}

func TestTheSessionCookieSignsTheRequestIn(t *testing.T) {
	t.Parallel()
	server := newCookieSessionServer(t)
	session := cookieNamed(server.signUp(map[string]string{sessionModeHeader: sessionModeCookie}), SessionCookieName)

	if got := server.do(http.MethodGet, "/api/v1/auth/me", "", nil, session).Code; got != http.StatusOK {
		t.Fatalf("with the cookie: status %d, want 200", got)
	}
	if got := server.do(http.MethodGet, "/api/v1/auth/me", "", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("without it: status %d, want 401", got)
	}
	// A bearer token wins over the cookie: a client that sends one is judged by it.
	bad := map[string]string{"Authorization": "Bearer not-a-token"}
	if got := server.do(http.MethodGet, "/api/v1/auth/me", "", bad, session).Code; got != http.StatusUnauthorized {
		t.Fatalf("a bad bearer with a good cookie: status %d, want 401", got)
	}
}

func TestSigningOutEndsTheCookieSession(t *testing.T) {
	t.Parallel()
	server := newCookieSessionServer(t)
	signedUp := server.signUp(map[string]string{sessionModeHeader: sessionModeCookie})
	session, refresh := cookieNamed(signedUp, SessionCookieName), cookieNamed(signedUp, RefreshCookieName)

	out := server.do(http.MethodPost, "/api/v1/auth/sign-out", "", nil, session, refresh)
	if out.Code != http.StatusOK {
		t.Fatalf("sign-out: status %d", out.Code)
	}
	for _, name := range []string{SessionCookieName, RefreshCookieName} {
		if cleared := cookieNamed(out, name); cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" {
			t.Errorf("%s is not cleared: %+v", name, cleared)
		}
	}
	if got := server.do(http.MethodGet, "/api/v1/auth/me", "", nil, session).Code; got != http.StatusUnauthorized {
		t.Fatalf("the old session cookie still works: status %d", got)
	}
	if got := server.do(http.MethodPost, "/api/v1/auth/refresh", "", nil, refresh).Code; got != http.StatusUnauthorized {
		t.Fatalf("the old refresh cookie still works: status %d", got)
	}
}

func TestTheRefreshCookieRenewsTheSession(t *testing.T) {
	t.Parallel()
	server := newCookieSessionServer(t)
	refresh := cookieNamed(server.signUp(map[string]string{sessionModeHeader: sessionModeCookie}), RefreshCookieName)

	renewed := server.do(http.MethodPost, "/api/v1/auth/refresh", "", map[string]string{sessionModeHeader: sessionModeCookie}, refresh)
	if renewed.Code != http.StatusOK {
		t.Fatalf("refresh with only the cookie: status %d: %s", renewed.Code, renewed.Body)
	}
	if cookieNamed(renewed, SessionCookieName) == nil {
		t.Error("the refresh set no new session cookie")
	}
}

// Two sign-ins in the same second used to produce the same token, so signing out of
// one ended the other.
func TestSigningOutOfOneSessionLeavesAnotherOfTheSameUser(t *testing.T) {
	t.Parallel()
	jwtService := NewJWT("test-secret")
	first, _, err := jwtService.Sign("user-1", "workspace-1", false, nil, "password")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := jwtService.Sign("user-1", "workspace-1", false, nil, "password")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two sessions of one user are the same token")
	}

	jwtService.Revoke(first)

	if _, err := jwtService.Verify(first); err == nil {
		t.Error("the revoked session still verifies")
	}
	if _, err := jwtService.Verify(second); err != nil {
		t.Errorf("signing out of one session ended the other: %v", err)
	}
}
