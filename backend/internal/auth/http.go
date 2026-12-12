package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

type VerifyOptions struct {
	AllowQueryToken bool
	Optional        bool
	// AllowPasswordChange lets a session that must still change its password
	// through. Only the routes needed to change it set this.
	AllowPasswordChange bool
}

// PasswordChangeRequiredMessage answers every other route for such a session.
const PasswordChangeRequiredMessage = "password change required"

type sessionContextKey struct{}

func PopulateSession(jwt *JWTService, options VerifyOptions) func(http.Handler) http.Handler {
	options.Optional = true
	return withSession(jwt, options)
}

func RequireSession(jwt *JWTService, options VerifyOptions) func(http.Handler) http.Handler {
	options.Optional = false
	return withSession(jwt, options)
}

func RequireAdmin(jwt *JWTService) func(http.Handler) http.Handler {
	inner := RequireSession(jwt, VerifyOptions{})
	return func(next http.Handler) http.Handler {
		return inner(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, ok := SessionFromContext(r.Context())
			if !ok || !claims.IsAdmin {
				writeSessionError(w, http.StatusForbidden, "Admin access required.")
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}

// SessionFromContext is the signed-in session. One that must still change its
// password is not signed in yet, so whatever authorizes by this refuses it.
func SessionFromContext(ctx context.Context) (*Claims, bool) {
	claims, ok := SessionIdentity(ctx)
	if !ok || claims.PasswordChangeRequired {
		return nil, false
	}
	return claims, true
}

// SessionIdentity is who sent the request, whatever they may do. Audit records
// and traces use it.
func SessionIdentity(ctx context.Context) (*Claims, bool) {
	if ctx == nil {
		return nil, false
	}
	claims, ok := ctx.Value(sessionContextKey{}).(*Claims)
	return claims, ok && claims != nil
}

func withSession(jwt *JWTService, options VerifyOptions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if next == nil {
			next = http.NotFoundHandler()
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serve := func(claims *Claims) {
				if !options.Optional && claims.PasswordChangeRequired && !options.AllowPasswordChange {
					writeSessionError(w, http.StatusForbidden, PasswordChangeRequiredMessage)
					return
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionContextKey{}, claims)))
			}

			if claims, ok := SessionIdentity(r.Context()); ok {
				serve(claims)
				return
			}

			token, present := tokenFromRequest(r, options.AllowQueryToken)
			if !present {
				if options.Optional {
					next.ServeHTTP(w, r)
					return
				}
				writeSessionError(w, http.StatusUnauthorized, "Sign in required.")
				return
			}

			claims, err := jwt.Verify(token)
			if err != nil {
				if options.Optional {
					next.ServeHTTP(w, r)
					return
				}
				writeSessionError(w, http.StatusUnauthorized, "Session expired or invalid.")
				return
			}

			serve(claims)
		})
	}
}

func tokenFromRequest(r *http.Request, allowQueryToken bool) (string, bool) {
	if r == nil {
		return "", false
	}

	bearer := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(bearer, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(bearer, "Bearer "))
		if token != "" {
			return token, true
		}
	}

	// A browser's session is in a cookie. It comes after the header, so a client
	// that sends a bearer token is judged by that token alone.
	if token := cookieValue(r, SessionCookieName); token != "" {
		return token, true
	}

	if !allowQueryToken {
		return "", false
	}

	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		return "", false
	}
	return token, true
}

func writeSessionError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
