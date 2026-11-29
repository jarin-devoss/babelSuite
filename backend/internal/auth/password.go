package auth

import (
	"crypto/rand"
	"math/big"
	"strings"
)

// An admin password shorter than this is weak.
const minAdminPasswordLength = 12

// knownPasswords are guessable ones long enough to pass the length rule.
var knownPasswords = map[string]bool{
	"administrator":    true,
	"babelsuite123":    true,
	"changemechangeme": true,
	"password1234":     true,
	"passwordpassword": true,
}

func isWeakPassword(password string) bool {
	return len(password) < minAdminPasswordLength || knownPasswords[strings.ToLower(password)]
}

// passwordPolicyError says why a password may not be chosen, or nothing.
func passwordPolicyError(password string) string {
	if len(password) < 8 {
		return "Password must be at least 8 characters."
	}
	if !hasUpperRE.MatchString(password) || !hasLowerRE.MatchString(password) || !hasDigitRE.MatchString(password) {
		return "Password must contain at least one uppercase letter, one lowercase letter, and one number."
	}
	return ""
}

const (
	generatedPasswordLength = 16
	// Without the characters that look alike: 0 O, 1 l I.
	passwordAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

// generatePassword is a random password that meets the policy.
func generatePassword() (string, error) {
	limit := big.NewInt(int64(len(passwordAlphabet)))
	for {
		password := make([]byte, generatedPasswordLength)
		for i := range password {
			n, err := rand.Int(rand.Reader, limit)
			if err != nil {
				return "", err
			}
			password[i] = passwordAlphabet[n.Int64()]
		}
		if passwordPolicyError(string(password)) == "" {
			return string(password), nil
		}
	}
}
