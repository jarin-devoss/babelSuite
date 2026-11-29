package platform

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/auth"
)

// secretValues are every secret the settings below hold. None of them may leave
// the server through the API.
var secretValues = []string{"registry-pw-1", "smtp-pw-1", "tls-key-1", "k8s-token-1", "proxy-pw-1"}

func secretSettings() *PlatformSettings {
	return &PlatformSettings{
		Mode: "local",
		Agents: []ExecutionAgent{{
			AgentID: "local-docker", Name: "Local", Type: "local", Enabled: true, Default: true,
			TLSKey: "tls-key-1", ServiceAccountToken: "k8s-token-1",
		}},
		Registries: []OCIRegistry{{RegistryID: "zot", Name: "Zot", Provider: "zot", RegistryURL: "http://localhost:5000", Username: "ci", Secret: "registry-pw-1"}},
		Secrets: SecretsConfig{
			Provider: "none",
			GlobalOverrides: []GlobalOverride{
				{Key: "PROXY_PASSWORD", Value: "proxy-pw-1", Sensitive: true},
				{Key: "HTTPS_PROXY", Value: "http://proxy:8080"},
			},
		},
		Notifications: NotificationsConfig{SMTP: SMTPNotificationsConfig{Host: "mail", Port: 587, Password: "smtp-pw-1"}},
	}
}

// secretsServer is the platform API over a settings file holding secretSettings.
func secretsServer(t *testing.T) (*FileStore, func(method, body string, admin bool) *httptest.ResponseRecorder) {
	t.Helper()
	store := NewFileStore(filepath.Join(t.TempDir(), "configuration.yaml"))
	if err := store.Save(secretSettings()); err != nil {
		t.Fatal(err)
	}
	jwt := auth.NewJWT("test-secret")
	mux := http.NewServeMux()
	NewHandler(store, jwt).Register(mux)
	return store, func(method, body string, admin bool) *httptest.ResponseRecorder {
		token, _, err := jwt.Sign("user-1", "workspace-1", admin, nil, "password")
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(method, "/api/v1/platform-settings", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		return response
	}
}

func TestSettingsAPINeverReturnsASecret(t *testing.T) {
	_, call := secretsServer(t)
	// The settings are an admin's: agent addresses, registry URLs and values not
	// marked sensitive are not for every signed-in user.
	if response := call(http.MethodGet, "", false); response.Code != http.StatusForbidden {
		t.Errorf("a signed-in user: GET = %d %s, want 403", response.Code, response.Body)
	}
	response := call(http.MethodGet, "", true)
	if response.Code != http.StatusOK {
		t.Fatalf("an admin: GET = %d %s", response.Code, response.Body)
	}
	for _, secret := range secretValues {
		if strings.Contains(response.Body.String(), secret) {
			t.Errorf("an admin was sent %q", secret)
		}
	}
	if !strings.Contains(response.Body.String(), "http://proxy:8080") {
		t.Error("a value not marked sensitive must still be shown")
	}
}

// The UI sends back what it was given, blanks included, and a blank keeps what
// is stored.
func TestSavingWhatTheAPIReturnedKeepsTheSecrets(t *testing.T) {
	store, call := secretsServer(t)
	shown := call(http.MethodGet, "", true).Body.String()

	saved := call(http.MethodPut, shown, true)
	if saved.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", saved.Code, saved.Body)
	}
	for _, secret := range secretValues {
		if strings.Contains(saved.Body.String(), secret) {
			t.Errorf("the save reply carried %q", secret)
		}
	}
	settings, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := []string{
		settings.Registries[0].Secret, settings.Notifications.SMTP.Password,
		settings.Agents[0].TLSKey, settings.Agents[0].ServiceAccountToken,
		settings.Secrets.GlobalOverrides[0].Value,
	}
	for index, want := range secretValues {
		if got[index] != want {
			t.Errorf("secret %d = %q after a save, want %q", index, got[index], want)
		}
	}
}

func TestANewSecretReplacesTheStoredOne(t *testing.T) {
	store, call := secretsServer(t)
	var payload PlatformSettings
	if err := json.Unmarshal(call(http.MethodGet, "", true).Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	payload.Registries[0].Secret = "rotated"
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if response := call(http.MethodPut, string(body), true); response.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", response.Code, response.Body)
	}
	settings, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if settings.Registries[0].Secret != "rotated" {
		t.Fatalf("secret = %q, want the new one", settings.Registries[0].Secret)
	}
}

// Unmarking an override must not turn its stored secret into a value the API
// then shows.
func TestUnmarkingAnOverrideDoesNotRevealIt(t *testing.T) {
	_, call := secretsServer(t)
	var payload PlatformSettings
	if err := json.Unmarshal(call(http.MethodGet, "", true).Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	payload.Secrets.GlobalOverrides[0].Sensitive = false
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	saved := call(http.MethodPut, string(body), true)
	if saved.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", saved.Code, saved.Body)
	}
	for _, response := range []string{saved.Body.String(), call(http.MethodGet, "", true).Body.String()} {
		if strings.Contains(response, "proxy-pw-1") {
			t.Fatal("the unmarked override showed the secret it held")
		}
	}
}

func TestSecretReferencesAreKeptAndResolved(t *testing.T) {
	t.Setenv("BABELSUITE_SECRET_ZOT", "from-env")
	dir := t.TempDir()
	t.Setenv("BABELSUITE_SECRET_DIR", dir)
	keyFile := filepath.Join(dir, "smtp")
	if err := os.WriteFile(keyFile, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, call := secretsServer(t)
	var payload PlatformSettings
	if err := json.Unmarshal(call(http.MethodGet, "", true).Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	payload.Registries[0].Secret = "${env:BABELSUITE_SECRET_ZOT}"
	payload.Notifications.SMTP.Password = "${file:" + filepath.ToSlash(keyFile) + "}"
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	saved := call(http.MethodPut, string(body), true)
	if saved.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", saved.Code, saved.Body)
	}
	if !strings.Contains(saved.Body.String(), "${env:BABELSUITE_SECRET_ZOT}") {
		t.Error("a reference is only a name, and must be shown")
	}
	settings, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := ResolveSecret(settings.Registries[0].Secret); got != "from-env" {
		t.Errorf("env reference resolved to %q", got)
	}
	if got := ResolveSecret(settings.Notifications.SMTP.Password); got != "from-file" {
		t.Errorf("file reference resolved to %q", got)
	}
}

func TestAnUnreadableSecretReferenceIsRefused(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BABELSUITE_SECRET_DIR", dir)
	missing := filepath.ToSlash(dir) + "/none"
	_, call := secretsServer(t)
	for reference, want := range map[string]string{
		"${env:BABELSUITE_SECRET_NOT_SET}": "registries[zot].secret: the environment variable BABELSUITE_SECRET_NOT_SET is not set",
		"${file:" + missing + "}":          "registries[zot].secret: the file " + missing + " cannot be read",
		"${env:JWT_SECRET}":                "registries[zot].secret: only variables starting BABELSUITE_SECRET_ can be referred to",
	} {
		var payload PlatformSettings
		if err := json.Unmarshal(call(http.MethodGet, "", true).Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		payload.Registries[0].Secret = reference
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		response := call(http.MethodPut, string(body), true)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), want) {
			t.Errorf("%s: PUT = %d %s, want 400 naming the field", reference, response.Code, response.Body)
		}
	}
}

// The plugin list carries each plugin's Lua source.
func TestOnlyAnAdminListsPlugins(t *testing.T) {
	store := NewFileStore(filepath.Join(t.TempDir(), "configuration.yaml"))
	if err := store.Save(secretSettings()); err != nil {
		t.Fatal(err)
	}
	jwt := auth.NewJWT("test-secret")
	mux := http.NewServeMux()
	NewHandler(store, jwt).Register(mux)
	for admin, want := range map[bool]int{false: http.StatusForbidden, true: http.StatusOK} {
		token, _, err := jwt.Sign("user-1", "workspace-1", admin, nil, "password")
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodGet, "/api/v1/platform-settings/plugins", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != want {
			t.Errorf("admin=%v: GET = %d %s, want %d", admin, response.Code, response.Body, want)
		}
	}
}
