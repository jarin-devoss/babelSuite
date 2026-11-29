package platform

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// A secret field may name where the server finds the secret instead of holding
// it, so that the settings file never contains it:
//
//	${env:NAME}           an environment variable of the server
//	${file:/path/to/key}  a file the server can read, such as a mounted secret
var secretReference = regexp.MustCompile(`^\$\{(env|file):([^{}]+)\}$`)

// IsSecretReference reports whether value names where a secret is.
func IsSecretReference(value string) bool {
	return secretReference.MatchString(strings.TrimSpace(value))
}

// readSecretReference is the secret value names. ok is false when value is not
// a reference; err says why a reference cannot be read.
func readSecretReference(value string) (secret string, ok bool, err error) {
	match := secretReference.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return "", false, nil
	}
	source, name := match[1], strings.TrimSpace(match[2])
	if source == "env" {
		secret, found := os.LookupEnv(name)
		if !found {
			return "", true, fmt.Errorf("the environment variable %s is not set", name)
		}
		return secret, true, nil
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return "", true, fmt.Errorf("the file %s cannot be read: %w", name, err)
	}
	// Files written by an editor or a secret mount often end in a newline.
	return strings.TrimRight(string(data), "\r\n"), true, nil
}

// ResolveSecret is the secret a settings field stands for: what a reference
// names, and the field itself otherwise. Whatever uses a secret calls it, so a
// reference is never written back as the value. A reference that has stopped
// being readable gives an empty secret; loading the settings reports it.
func ResolveSecret(value string) string {
	secret, ok, _ := readSecretReference(value)
	if !ok {
		return value
	}
	return secret
}

// secretField is one place in the settings that holds a secret.
type secretField struct {
	// id names the field the same way before and after an edit.
	id    string
	value *string
}

func secretFields(settings *PlatformSettings) []secretField {
	fields := []secretField{{id: "notifications.smtp.password", value: &settings.Notifications.SMTP.Password}}
	for i := range settings.Registries {
		registry := &settings.Registries[i]
		fields = append(fields, secretField{id: "registries[" + registry.RegistryID + "].secret", value: &registry.Secret})
	}
	for i := range settings.Agents {
		agent := &settings.Agents[i]
		fields = append(fields,
			secretField{id: "agents[" + agent.AgentID + "].tlsKey", value: &agent.TLSKey},
			secretField{id: "agents[" + agent.AgentID + "].serviceAccountToken", value: &agent.ServiceAccountToken},
		)
	}
	for i := range settings.Secrets.GlobalOverrides {
		override := &settings.Secrets.GlobalOverrides[i]
		if override.Sensitive || IsSecretReference(override.Value) {
			fields = append(fields, secretField{id: "secrets.globalOverrides[" + override.Key + "].value", value: &override.Value})
		}
	}
	return fields
}

// redactSettings is a copy of settings with every secret blanked, which is all
// the API ever sends. A reference is only the name of a variable, so it stays.
func redactSettings(s *PlatformSettings) *PlatformSettings {
	if s == nil {
		return nil
	}
	out := *s
	out.Agents = slices.Clone(s.Agents)
	out.Registries = slices.Clone(s.Registries)
	out.Secrets.GlobalOverrides = slices.Clone(s.Secrets.GlobalOverrides)
	for _, field := range secretFields(&out) {
		if !IsSecretReference(*field.value) {
			*field.value = ""
		}
	}
	return &out
}

// keepStoredSecrets fills each secret an edit left blank with the stored one:
// the API never sent it, so a blank means unchanged.
func keepStoredSecrets(edited, stored *PlatformSettings) {
	kept := map[string]string{}
	for _, field := range secretFields(stored) {
		kept[field.id] = *field.value
	}
	// An override that is no longer marked sensitive is not a secret field, so
	// it keeps what was sent: restoring the stored secret into it would make the
	// next read show it.
	for _, field := range secretFields(edited) {
		if *field.value == "" {
			*field.value = kept[field.id]
		}
	}
}

// SecretValues is every secret the settings hold or refer to, so that what uses
// them can keep them out of its output.
func SecretValues(settings *PlatformSettings) []string {
	if settings == nil {
		return nil
	}
	var values []string
	for _, field := range secretFields(settings) {
		if value := ResolveSecret(*field.value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

// checkSecretReferences fails on a reference the server cannot read, which would
// otherwise become an empty password at the moment of use.
func checkSecretReferences(settings *PlatformSettings) error {
	for _, field := range secretFields(settings) {
		if _, _, err := readSecretReference(*field.value); err != nil {
			return fmt.Errorf("%s: %w", field.id, err)
		}
	}
	return nil
}
