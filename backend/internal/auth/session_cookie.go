package auth

import (
	"net/http"
	"strings"
	"time"
)

const (
	// SessionCookieName holds the session token for a browser. It is HttpOnly,
	// so no script on the page can read it, which is the point: a token kept in
	// the page's own storage is read by whatever script runs there.
	SessionCookieName = "babelsuite_session"
	// RefreshCookieName holds the refresh token. It is sent only to the refresh
	// route.
	RefreshCookieName = "babelsuite_refresh"
	refreshCookiePath = "/api/v1/auth/refresh"

	// sessionModeHeader asks for a session that lives in cookies alone: the
	// answer then leaves the tokens out of its body. A client that does not send
	// it (the command line, the agents, a script) still gets them, to send as a
	// bearer token.
	sessionModeHeader = "X-BabelSuite-Session"
	sessionModeCookie = "cookie"
)

// wantsCookieOnlySession reports whether the caller asked for tokens to stay out
// of the body.
func wantsCookieOnlySession(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get(sessionModeHeader)), sessionModeCookie)
}

// writeSession answers with a signed-in session: the tokens go into cookies for
// a browser, and into the body for whoever did not ask to keep them out of it.
func (h *Handler) writeSession(w http.ResponseWriter, r *http.Request, status int, response authResponse) {
	secure := h.requestIsSecure(r)
	setTokenCookie(w, SessionCookieName, "/", response.Token, response.ExpiresAt, secure)
	setTokenCookie(w, RefreshCookieName, refreshCookiePath, response.RefreshToken, response.RefreshExpiresAt, secure)
	if wantsCookieOnlySession(r) {
		response.Token = ""
		response.RefreshToken = ""
		response.RefreshExpiresAt = time.Time{}
	}
	writeJSON(w, status, response)
}

// clearSessionCookies ends the browser's session.
func (h *Handler) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	secure := h.requestIsSecure(r)
	setTokenCookie(w, SessionCookieName, "/", "", time.Time{}, secure)
	setTokenCookie(w, RefreshCookieName, refreshCookiePath, "", time.Time{}, secure)
}

func setTokenCookie(w http.ResponseWriter, name, path, value string, expires time.Time, secure bool) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
	switch {
	case value == "":
		cookie.MaxAge = -1
	case !expires.IsZero():
		cookie.Expires = expires
	}
	http.SetCookie(w, cookie)
}

// cookieValue is the value of the named cookie, or "".
func cookieValue(r *http.Request, name string) string {
	cookie, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}
