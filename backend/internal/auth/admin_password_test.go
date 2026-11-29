package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

var announcedRE = regexp.MustCompile(`Sign in as (\S+) with the password (\S+)`)

// seedGenerated seeds an empty store without a password and returns what was
// announced.
func seedGenerated(t *testing.T, stub *stubStore) (email, password string) {
	t.Helper()
	var out bytes.Buffer
	Seed(context.Background(), stub, AdminSeed{FrontendURL: "https://suites.example.com:8443", PasswordAuth: true, Announce: &out})
	match := announcedRE.FindStringSubmatch(out.String())
	if match == nil {
		t.Fatalf("nothing was announced: %q", out.String())
	}
	return match[1], match[2]
}

func TestSeedGeneratesAPasswordAndRequiresChangingIt(t *testing.T) {
	stub := newStubStore()
	email, password := seedGenerated(t, stub)
	if email != "admin@suites.example.com" {
		t.Errorf("email = %q", email)
	}
	if len(password) != generatedPasswordLength || passwordPolicyError(password) != "" || isWeakPassword(password) {
		t.Errorf("a poor password was generated: %q", password)
	}
	user, err := stub.GetUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatal(err)
	}
	if !user.IsAdmin || !user.PasswordChangeRequired {
		t.Errorf("user = %+v", user)
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PassHash), []byte(password)) != nil {
		t.Error("the announced password is not the account's")
	}

}

// A password missed in the log must not lock the install out: until it is
// changed, every start makes and shows another. Once changed, none is touched.
func TestAStartReplacesAGeneratedPasswordUntilItIsChanged(t *testing.T) {
	stub := newStubStore()
	email, first := seedGenerated(t, stub)
	_, second := seedGenerated(t, stub)
	if first == second {
		t.Fatal("the same password was generated twice")
	}
	user, err := stub.GetUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatal(err)
	}
	if !user.PasswordChangeRequired || bcrypt.CompareHashAndPassword([]byte(user.PassHash), []byte(second)) != nil {
		t.Fatalf("the account does not have the newest password: %+v", user)
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PassHash), []byte(first)) == nil {
		t.Error("the missed password still works")
	}
	if len(stub.usersByID) != 1 {
		t.Errorf("%d accounts", len(stub.usersByID))
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("A-chosen-passw0rd"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := stub.UpdatePassword(context.Background(), user.UserID, string(hash)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	Seed(context.Background(), stub, AdminSeed{FrontendURL: "https://suites.example.com", PasswordAuth: true, Announce: &out})
	if out.Len() != 0 || user.PassHash != string(hash) {
		t.Errorf("a chosen password was replaced: %q", out.String())
	}
}

// An install that already has an admin must not gain one when ADMIN_PASSWORD or
// ADMIN_EMAIL is absent.
func TestSeedAddsNoAccountBesideAnExistingAdmin(t *testing.T) {
	stub := newStubStore()
	Seed(context.Background(), stub, AdminSeed{Email: "root@example.com", Password: "a-long-password-1"})

	var out bytes.Buffer
	for _, seed := range []AdminSeed{
		{PasswordAuth: true},
		{Email: "other@example.com", PasswordAuth: true},
		{Password: "a-long-password-1", PasswordAuth: true},
	} {
		seed.Announce = &out
		Seed(context.Background(), stub, seed)
	}
	if out.Len() != 0 || len(stub.usersByID) != 1 {
		t.Fatalf("announced %q, %d accounts", out.String(), len(stub.usersByID))
	}
}

func TestSeedWithAGivenPasswordRequiresNoChange(t *testing.T) {
	stub := newStubStore()
	Seed(context.Background(), stub, AdminSeed{Email: "admin@example.com", Password: "admin", PasswordAuth: true})
	user, err := stub.GetUserByEmail(context.Background(), "admin@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if user.PasswordChangeRequired {
		t.Error("a given password must keep working as it is")
	}
}

func TestTheGeneratedAddressIsAlwaysUsable(t *testing.T) {
	for frontendURL, want := range map[string]string{
		"https://Suites.Example.com/ui": "suites.example.com",
		"http://localhost:5173":         "localhost",
		"http://127.0.0.1:8090":         "localhost",
		"http://[::1]:8090":             "localhost",
		"":                              "localhost",
	} {
		if got := frontendHost(frontendURL); got != want {
			t.Errorf("frontendHost(%q) = %q, want %q", frontendURL, got, want)
		}
	}
}

func TestSeedGeneratesNothingWithoutPasswordSignIn(t *testing.T) {
	stub := newStubStore()
	Seed(context.Background(), stub, AdminSeed{Email: "admin@example.com"})
	if len(stub.usersByID) != 0 {
		t.Fatal("an account nobody can sign in to was created")
	}
}

type authServer struct {
	t   *testing.T
	mux *http.ServeMux
}

func newAuthServer(t *testing.T, stub *stubStore) authServer {
	jwt := NewJWT("test-secret")
	mux := http.NewServeMux()
	NewHandler(stub, jwt, testAuthConfig()).Register(mux)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /protected", RequireSession(jwt, VerifyOptions{})(ok))
	mux.Handle("GET /admin", RequireAdmin(jwt)(ok))
	// Like the global middleware, then a handler that only reads the session.
	mux.Handle("GET /optional", PopulateSession(jwt, VerifyOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, signedIn := SessionFromContext(r.Context()); signedIn {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})))
	return authServer{t: t, mux: mux}
}

func (s authServer) call(method, path, token string, body any) (int, authResponse, string) {
	s.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			s.t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, &payload)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, request)
	var response authResponse
	_ = json.Unmarshal(recorder.Body.Bytes(), &response)
	return recorder.Code, response, strings.TrimSpace(recorder.Body.String())
}

func TestAGeneratedPasswordLimitsTheSessionUntilItIsChanged(t *testing.T) {
	stub := newStubStore()
	email, password := seedGenerated(t, stub)
	server := newAuthServer(t, stub)

	code, session, body := server.call(http.MethodPost, "/api/v1/auth/sign-in", "", signInRequest{Email: email, Password: password})
	if code != http.StatusOK || !session.PasswordChangeRequired {
		t.Fatalf("sign-in = %d %s", code, body)
	}
	for _, path := range []string{"/protected", "/admin"} {
		code, _, body := server.call(http.MethodGet, path, session.Token, nil)
		if code != http.StatusForbidden || !strings.Contains(body, PasswordChangeRequiredMessage) {
			t.Errorf("%s = %d %s, want 403", path, code, body)
		}
	}
	if code, _, _ := server.call(http.MethodGet, "/optional", session.Token, nil); code != http.StatusUnauthorized {
		t.Errorf("a handler reading the session saw it as signed in: %d", code)
	}
	if code, me, body := server.call(http.MethodGet, "/api/v1/auth/me", session.Token, nil); code != http.StatusOK || !me.PasswordChangeRequired {
		t.Errorf("me = %d %s", code, body)
	}

	code, refreshed, body := server.call(http.MethodPost, "/api/v1/auth/refresh", "", refreshRequest{RefreshToken: session.RefreshToken})
	if code != http.StatusOK || !refreshed.PasswordChangeRequired {
		t.Errorf("a refresh = %d %s, want a session that is still limited", code, body)
	}

	change := func(current, next string) (int, authResponse, string) {
		return server.call(http.MethodPost, "/api/v1/auth/change-password", session.Token, changePasswordRequest{CurrentPassword: current, NewPassword: next})
	}
	for name, attempt := range map[string][2]string{
		"a wrong current password": {"not-it", "A-better-passw0rd"},
		"a short one":              {password, "Short1a"},
		"a weak admin one":         {password, "Passw0rd"},
		"the same one":             {password, password},
	} {
		if code, _, body := change(attempt[0], attempt[1]); code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, code, body)
		}
	}

	code, changed, body := change(password, "A-better-passw0rd")
	if code != http.StatusOK || changed.PasswordChangeRequired || changed.Token == "" {
		t.Fatalf("change = %d %s", code, body)
	}
	if code, _, body := server.call(http.MethodGet, "/protected", changed.Token, nil); code != http.StatusNoContent {
		t.Errorf("after the change = %d %s", code, body)
	}
	if code, _, _ := server.call(http.MethodGet, "/api/v1/auth/me", session.Token, nil); code != http.StatusUnauthorized {
		t.Errorf("the limited token still works: %d", code)
	}
	if code, again, body := server.call(http.MethodPost, "/api/v1/auth/sign-in", "", signInRequest{Email: email, Password: "A-better-passw0rd"}); code != http.StatusOK || again.PasswordChangeRequired {
		t.Errorf("signing in with the new password = %d %s", code, body)
	}
}

func TestAWeakAdminPasswordIsReportedUntilChanged(t *testing.T) {
	stub := newStubStore()
	Seed(context.Background(), stub, AdminSeed{Email: "admin@example.com", Password: "admin", PasswordAuth: true})
	server := newAuthServer(t, stub)

	code, session, body := server.call(http.MethodPost, "/api/v1/auth/sign-in", "", signInRequest{Email: "admin@example.com", Password: "admin"})
	if code != http.StatusOK || !session.WeakAdminPassword || session.PasswordChangeRequired {
		t.Fatalf("sign-in = %d %s", code, body)
	}
	if code, _, body := server.call(http.MethodGet, "/protected", session.Token, nil); code != http.StatusNoContent {
		t.Errorf("a weak password is a warning, not a limit: %d %s", code, body)
	}
	if _, me, body := server.call(http.MethodGet, "/api/v1/auth/me", session.Token, nil); !me.WeakAdminPassword {
		t.Errorf("me = %s", body)
	}
	code, changed, body := server.call(http.MethodPost, "/api/v1/auth/change-password", session.Token,
		changePasswordRequest{CurrentPassword: "admin", NewPassword: "A-better-passw0rd"})
	if code != http.StatusOK || changed.WeakAdminPassword {
		t.Fatalf("change = %d %s", code, body)
	}
}
