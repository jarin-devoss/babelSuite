package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// signUpStatuses posts n sign-ups from one address and returns each status.
func signUpStatuses(t *testing.T, config Config, n int) []int {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(newStubStore(), NewJWT("test-secret"), config).Register(mux)

	statuses := make([]int, 0, n)
	for range n {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/sign-up", strings.NewReader("{}"))
		request.RemoteAddr = "192.0.2.1:1234"
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		statuses = append(statuses, recorder.Code)
	}
	return statuses
}

func TestSignUpIsLimitedAtTheConfiguredNumber(t *testing.T) {
	for name, test := range map[string]struct {
		limits  RateLimits
		allowed int
	}{
		"the default":    {RateLimits{}, 5},
		"a lower limit":  {RateLimits{SignUp: 2}, 2},
		"a higher limit": {RateLimits{SignUp: 8}, 8},
		"a bad value":    {RateLimits{SignUp: -1}, 5},
	} {
		t.Run(name, func(t *testing.T) {
			config := testAuthConfig()
			config.RateLimits = test.limits
			for i, status := range signUpStatuses(t, config, test.allowed+1) {
				limited := status == http.StatusTooManyRequests
				if want := i == test.allowed; limited != want {
					t.Fatalf("request %d: status %d, limited %v, want %v", i+1, status, limited, want)
				}
			}
		})
	}
}
