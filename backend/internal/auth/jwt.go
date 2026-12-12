package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	TokenTTL             = 72 * time.Hour
	RefreshTokenTTL      = 7 * 24 * time.Hour
	tokenIssuer          = "babelsuite"
	tokenAudience        = "babelsuite.user.access"
	refreshTokenAudience = "babelsuite.user.refresh"
	tokenKeyID           = "v1"
)

type Claims struct {
	UserID      string   `json:"userId"`
	WorkspaceID string   `json:"workspaceId"`
	IsAdmin     bool     `json:"isAdmin"`
	Groups      []string `json:"groups,omitempty"`
	Provider    string   `json:"provider,omitempty"`
	SessionFlags
	jwt.RegisteredClaims
}

// SessionFlags is what a session says about its password.
type SessionFlags struct {
	// PasswordChangeRequired limits the session to reading itself, signing out
	// and choosing a new password.
	PasswordChangeRequired bool `json:"passwordChangeRequired,omitempty"`
	// WeakAdminPassword is set when an admin signed in with a weak password, so
	// that the UI can say so until it is changed.
	WeakAdminPassword bool `json:"weakAdminPassword,omitempty"`
}

func mergeFlags(flags []SessionFlags) SessionFlags {
	var merged SessionFlags
	for _, flag := range flags {
		merged.PasswordChangeRequired = merged.PasswordChangeRequired || flag.PasswordChangeRequired
		merged.WeakAdminPassword = merged.WeakAdminPassword || flag.WeakAdminPassword
	}
	return merged
}

type JWTService struct {
	secret    []byte
	mu        sync.RWMutex
	blocklist map[string]time.Time
}

func NewJWT(secret string) *JWTService {
	return &JWTService{
		secret:    []byte(secret),
		blocklist: make(map[string]time.Time),
	}
}

func (j *JWTService) Sign(userID, workspaceID string, isAdmin bool, groups []string, provider string, flags ...SessionFlags) (string, time.Time, error) {
	expiresAt := time.Now().UTC().Add(TokenTTL)
	claims := Claims{
		UserID:       userID,
		WorkspaceID:  workspaceID,
		IsAdmin:      isAdmin,
		Groups:       groups,
		Provider:     provider,
		SessionFlags: mergeFlags(flags),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
			Issuer:    tokenIssuer,
			ID:        uuid.NewString(),
			Audience:  jwt.ClaimStrings{tokenAudience},
		},
	}

	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	t.Header["kid"] = tokenKeyID
	token, err := t.SignedString(j.secret)
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

func (j *JWTService) SignRefresh(userID, workspaceID string, isAdmin bool, provider string, flags ...SessionFlags) (string, time.Time, error) {
	expiresAt := time.Now().UTC().Add(RefreshTokenTTL)
	claims := Claims{
		UserID:       userID,
		WorkspaceID:  workspaceID,
		IsAdmin:      isAdmin,
		Provider:     provider,
		SessionFlags: mergeFlags(flags),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(time.Now().UTC()),
			Issuer:    tokenIssuer,
			ID:        uuid.NewString(),
			Audience:  jwt.ClaimStrings{refreshTokenAudience},
		},
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	t.Header["kid"] = tokenKeyID
	token, err := t.SignedString(j.secret)
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

func (j *JWTService) VerifyRefresh(tokenStr string) (*Claims, error) {
	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		&Claims{},
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, errors.New("unexpected signing method")
			}
			if kid, ok := t.Header["kid"].(string); ok && kid != tokenKeyID {
				return nil, errors.New("unrecognized token key")
			}
			return j.secret, nil
		},
		jwt.WithIssuedAt(),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(refreshTokenAudience),
	)
	if err != nil {
		return nil, err
	}
	claims, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		return nil, errors.New("invalid refresh token")
	}
	if j.isRevoked(tokenStr) {
		return nil, errors.New("refresh token has been revoked")
	}
	return claims, nil
}

func (j *JWTService) Verify(tokenStr string) (*Claims, error) {
	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		&Claims{},
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, errors.New("unexpected signing method")
			}
			if kid, ok := t.Header["kid"].(string); ok && kid != tokenKeyID {
				return nil, errors.New("unrecognized token key")
			}
			return j.secret, nil
		},
		jwt.WithIssuedAt(),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(tokenAudience),
	)
	if err != nil {
		return nil, err
	}

	claims, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		return nil, errors.New("invalid token")
	}

	if j.isRevoked(tokenStr) {
		return nil, errors.New("token has been revoked")
	}

	return claims, nil
}

func (j *JWTService) Revoke(tokenStr string) {
	expiry := time.Now().UTC().Add(RefreshTokenTTL)
	h := hashToken(tokenStr)

	j.mu.Lock()
	defer j.mu.Unlock()
	j.blocklist[h] = expiry
	j.pruneExpiredLocked()
}

func (j *JWTService) isRevoked(tokenStr string) bool {
	h := hashToken(tokenStr)
	j.mu.RLock()
	exp, found := j.blocklist[h]
	j.mu.RUnlock()
	if !found {
		return false
	}
	if time.Now().UTC().After(exp) {
		j.mu.Lock()
		delete(j.blocklist, h)
		j.mu.Unlock()
		return false
	}
	return true
}

func (j *JWTService) pruneExpiredLocked() {
	now := time.Now().UTC()
	for h, exp := range j.blocklist {
		if now.After(exp) {
			delete(j.blocklist, h)
		}
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
