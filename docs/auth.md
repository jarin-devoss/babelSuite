---
title: Authentication
---

# Authentication

[Back to index](index.md)

BabelSuite supports two login modes: local email/password and OIDC single sign-on. Both produce a local JWT — the rest of the application sees the same session either way.

---

## Local Authentication

### Setup

The first start creates the admin account.

```bash
ADMIN_EMAIL=admin@example.com
ADMIN_PASSWORD=            # empty: generate one
```

| What is set | What happens |
|-------------|--------------|
| No `ADMIN_PASSWORD` | If there is no admin yet, one is created with a random password, printed to the server's standard error. The first sign-in must choose a new password before anything else works. **Until it does, every start replaces the password and prints the new one.** `ADMIN_EMAIL` defaults to `admin@<host of FRONTEND_URL>` |
| `ADMIN_PASSWORD` | The account is created with it and no change is required |
| A weak one (under 12 characters, or a common one) | The server warns at every start, and the UI shows a banner to an admin who signs in with it |

The generated password goes to standard error and not to the logger, so it is not exported to a log collector. Anyone who can read the process or pod log of the first start can read it, which is why it has to be changed.

An existing account is never modified: changing `ADMIN_PASSWORD` later does not change a password.

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `ADMIN_EMAIL` | — | Email for the seeded admin account |
| `ADMIN_PASSWORD` | — | Password for the seeded admin account. Empty: generated |
| `AUTH_PASSWORD_LOGIN_ENABLED` | `true` | Show the password login form |
| `AUTH_SIGNUP_ENABLED` | `false` | Allow new users to self-register. **Anyone who can reach the server can then create an account** |

---

## OIDC Single Sign-On

Set `OIDC_ENABLED=true` and the variables below (all listed in [Configuration](configuration.md#sso-oidc)). `OIDC_ISSUER_URL`, `OIDC_CLIENT_ID` and `OIDC_REDIRECT_URL` are required: with one missing the server does not start, and the error names it. With SSO on, `GET /api/v1/auth/sso/providers` lists the provider and `GET /api/v1/auth/oidc/login` redirects to it with a PKCE challenge.

### How It Works

1. User clicks **Sign in with SSO** — the frontend calls `GET /api/v1/auth/oidc/login`.
2. The backend generates a PKCE verifier and a state cookie, then redirects the browser to the provider's authorization endpoint.
3. The provider authenticates the user and redirects back to `GET /api/v1/auth/oidc/callback`.
4. The backend verifies the state cookie and exchanges the authorization code for tokens using the PKCE verifier.
5. The backend reads identity claims (`email`, `name`, and optionally `groups`) from the ID token.
6. If the user belongs to a group listed in `OIDC_ADMIN_GROUPS`, the session is issued with admin privileges.
7. The backend issues a local JWT and redirects the browser to `OIDC_FRONTEND_CALLBACK_URL` with a one-time `code`. The page trades the code at `GET /api/v1/auth/oidc/exchange`, and the answer sets the session cookie.

### Example Configuration

```bash
OIDC_ENABLED=true
OIDC_PROVIDER_ID=okta
OIDC_PROVIDER_NAME=Okta
OIDC_ISSUER_URL=https://your-org.okta.com
OIDC_CLIENT_ID=0oa...
OIDC_CLIENT_SECRET=...
OIDC_REDIRECT_URL=http://localhost:8090/api/v1/auth/oidc/callback
OIDC_FRONTEND_CALLBACK_URL=http://localhost:5173/auth/callback
OIDC_SCOPES=openid,profile,email,groups
OIDC_PKCE_ENABLED=true
OIDC_EMAIL_CLAIM=email
OIDC_NAME_CLAIM=name
OIDC_GROUPS_CLAIM=groups
OIDC_ADMIN_GROUPS=platform-admins,devops
```

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `OIDC_ENABLED` | `false` | Enable OIDC login |
| `OIDC_PROVIDER_ID` | — | Internal identifier for the provider |
| `OIDC_PROVIDER_NAME` | — | Display name shown on the sign-in button |
| `OIDC_ISSUER_URL` | — | OIDC discovery URL (without `/.well-known/...`) |
| `OIDC_CLIENT_ID` | — | Client ID registered with the provider |
| `OIDC_CLIENT_SECRET` | — | Client secret registered with the provider |
| `OIDC_REDIRECT_URL` | — | Backend callback URL — must match the provider |
| `OIDC_FRONTEND_CALLBACK_URL` | — | Frontend route that receives the one-time sign-in code after login |
| `OIDC_SCOPES` | `openid,profile,email,groups` | Comma-separated scopes to request |
| `OIDC_PKCE_ENABLED` | `true` | Use PKCE (recommended) |
| `OIDC_EMAIL_CLAIM` | `email` | Token claim for the user's email |
| `OIDC_NAME_CLAIM` | `name` | Token claim for the user's display name |
| `OIDC_GROUPS_CLAIM` | `groups` | Token claim that lists the user's group memberships |
| `OIDC_ADMIN_GROUPS` | — | Comma-separated list of groups that grant admin access |
| `AUTH_STATE_SECRET` | derived from `JWT_SECRET` | Secret used to sign the OIDC state cookie. Set it only to choose the value |

!!! note
    `OIDC_REDIRECT_URL` is the backend callback — it must be registered in your identity provider's allowed redirect URIs. `OIDC_FRONTEND_CALLBACK_URL` is where the browser lands after the backend finishes — it must match the frontend's `/auth/callback` route.

---

## Session Model

After successful login (either mode), the backend issues a signed JWT, and a session has two forms:

- **A browser** keeps it in an `HttpOnly`, `SameSite=Strict` cookie (`babelsuite_session`), so no script on the page can read it. The web app asks for this form with the `X-BabelSuite-Session: cookie` header, and the answer then leaves the token out of its body. A write made this way also carries the CSRF token (see [Operations](operations.md)). The refresh token is a second cookie, sent only to `/api/v1/auth/refresh`. `POST /api/v1/auth/sign-out` revokes the session and clears both cookies.
- **Everything else** (the command line, the MCP client, a script) gets the token in the body of the sign-in answer and presents it in the `Authorization: Bearer` header. The cookie is set for those clients too, and they can ignore it.

Protected route middleware:

- Verifies the JWT signature and expiry
- Populates request context with the caller's identity and role
- Takes the token from the `Authorization` header, then the session cookie. SSE streaming endpoints also accept a `?token=...` query parameter for clients that can set neither

---

## API Endpoints

| Method | Path | Auth required | Description |
|--------|------|--------------|-------------|
| `GET` | `/api/v1/auth/config` | No | Returns enabled login modes |
| `POST` | `/api/v1/auth/sign-up` | No | Register a new local user |
| `POST` | `/api/v1/auth/sign-in` | No | Sign in with email and password |
| `POST` | `/api/v1/auth/change-password` | Yes | Replace your password: `currentPassword`, `newPassword`. Returns a new session |
| `GET` | `/api/v1/auth/sso/providers` | No | List configured SSO providers |
| `GET` | `/api/v1/auth/oidc/login` | No | Start the OIDC login flow |
| `GET` | `/api/v1/auth/oidc/callback` | No | OIDC provider callback |
| `GET` | `/api/v1/auth/me` | Yes | Return the current session's user record |

---

## Frontend Routes

| Route | Description |
|-------|-------------|
| `/sign-in` | Login page — shows local form and/or SSO button based on config |
| `/sign-up` | Registration page (visible when `AUTH_SIGNUP_ENABLED=true`) |
| `/change-password` | Change your password. A session that still has a generated one is sent here |
| `/auth/callback` | Receives the one-time code from the OIDC backend redirect and trades it for a session |

---

## Common Issues

| Symptom | Cause | Fix |
|---------|-------|-----|
| Redirect loop after SSO | `OIDC_FRONTEND_CALLBACK_URL` points to backend instead of frontend | Set it to your frontend URL (`http://localhost:5173/auth/callback`) |
| `state mismatch` error | `AUTH_STATE_SECRET` changed between login start and callback | Use a stable, persistent secret |
| Admin rights not granted after SSO | Group claim not in token, or claim name wrong | Check `OIDC_GROUPS_CLAIM` and `OIDC_ADMIN_GROUPS` match your provider's token |
| "Sign-up is turned off" | `AUTH_SIGNUP_ENABLED` is `false`, the default | Set it to `true`, or use SSO. There is no API to create another local account |
| Every call answers `403 password change required` | The account still has the generated password | Sign in to the UI and choose one |
| The generated password was missed | It was in the log of an earlier start | Restart the server: while the password has not been changed, a new one is made and printed |

---

## See Also

- [Configuration](configuration.md) — full environment variable reference
- [API](api.md) — all route definitions
- [Platform Settings](platform.md) — secrets management
