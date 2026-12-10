package auth

import "strings"

type Config struct {
	FrontendURL         string
	APIBaseURL          string
	PasswordAuthEnabled bool
	SignUpEnabled       bool
	OIDC                OIDCConfig
	SMTP                SMTPConfig

	// SMTPProvider, when set, is asked for the SMTP settings at each request, so
	// a change made on the settings page applies without a restart. It takes
	// the place of SMTP.
	SMTPProvider func() SMTPConfig

	// TrustedProxyCIDRs lists CIDR ranges whose X-Forwarded-Proto headers are trusted.
	TrustedProxyCIDRs []string

	// RateLimits says how many requests a minute one address may make.
	RateLimits RateLimits
}

// RateLimits are requests per minute from one address. A value of zero or less
// means the default.
type RateLimits struct {
	SignIn int // sign-in, token refresh, password change: 10
	SignUp int // account creation: 5
	Reset  int // forgot-password and reset-password: 5
}

func (r RateLimits) withDefaults() RateLimits {
	pick := func(value, fallback int) int {
		if value > 0 {
			return value
		}
		return fallback
	}
	return RateLimits{SignIn: pick(r.SignIn, 10), SignUp: pick(r.SignUp, 5), Reset: pick(r.Reset, 5)}
}

type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

// SMTPSettings is the SMTP configuration in force now.
func (c Config) SMTPSettings() SMTPConfig {
	if c.SMTPProvider != nil {
		return c.SMTPProvider()
	}
	return c.SMTP
}

func (c SMTPConfig) Enabled() bool {
	return strings.TrimSpace(c.Host) != "" && strings.TrimSpace(c.From) != ""
}

type OIDCConfig struct {
	Enabled             bool
	ProviderID          string
	ProviderName        string
	IssuerURL           string
	ClientID            string
	ClientSecret        string
	RedirectURL         string
	FrontendCallbackURL string
	Scopes              []string
	PKCEEnabled         bool
	StateCookieName     string
	StateSecret         []byte
	EmailClaim          string
	NameClaim           string
	GroupsClaim         string
	AdminGroups         []string
}

func (c Config) OIDCEnabled() bool {
	return c.OIDC.Enabled && c.OIDC.IsConfigured()
}

func (c OIDCConfig) IsConfigured() bool {
	return strings.TrimSpace(c.IssuerURL) != "" &&
		strings.TrimSpace(c.ClientID) != "" &&
		strings.TrimSpace(c.RedirectURL) != "" &&
		len(c.StateSecret) > 0
}

func (c OIDCConfig) NormalizedProviderID() string {
	value := strings.TrimSpace(c.ProviderID)
	if value == "" {
		return "oidc"
	}
	return value
}

func (c OIDCConfig) NormalizedProviderName() string {
	value := strings.TrimSpace(c.ProviderName)
	if value == "" {
		return "Single Sign-On"
	}
	return value
}

func (c OIDCConfig) NormalizedStateCookieName() string {
	value := strings.TrimSpace(c.StateCookieName)
	if value == "" {
		return "babelsuite_oidc_state"
	}
	return value
}

func (c OIDCConfig) NormalizedScopes() []string {
	if len(c.Scopes) == 0 {
		return []string{"openid", "profile", "email", "groups"}
	}

	scopes := make([]string, 0, len(c.Scopes))
	for _, scope := range c.Scopes {
		scope = strings.TrimSpace(scope)
		if scope == "" {
			continue
		}
		scopes = append(scopes, scope)
	}
	if len(scopes) == 0 {
		return []string{"openid", "profile", "email", "groups"}
	}
	return scopes
}

func (c OIDCConfig) NormalizedEmailClaim() string {
	value := strings.TrimSpace(c.EmailClaim)
	if value == "" {
		return "email"
	}
	return value
}

func (c OIDCConfig) NormalizedNameClaim() string {
	value := strings.TrimSpace(c.NameClaim)
	if value == "" {
		return "name"
	}
	return value
}

func (c OIDCConfig) NormalizedGroupsClaim() string {
	value := strings.TrimSpace(c.GroupsClaim)
	if value == "" {
		return "groups"
	}
	return value
}
