package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A secret field may name where the server finds the secret instead of holding
// it, so that the settings file never contains it:
//
//	${env:BABELSUITE_SECRET_NAME}  a variable of the server
//	${file:/run/secrets/key}       a file under the secrets directory
//
// An admin of the app writes these, and the value then goes where they choose, so
// only what the operator put in these two places can be named.
var secretReference = regexp.MustCompile(`^\$\{(env|file):([^{}]+)\}$`)

const (
	// SecretVariablePrefix marks the variables the operator lets the settings,
	// and a profile's local secret references, name.
	SecretVariablePrefix = "BABELSUITE_SECRET_"
	// secretDirVariable names the directory whose files may be referred to.
	secretDirVariable = "BABELSUITE_SECRET_DIR"
	defaultSecretDir  = "/run/secrets"
)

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
		if !strings.HasPrefix(name, SecretVariablePrefix) || name == secretDirVariable {
			return "", true, fmt.Errorf("only variables starting %s can be referred to, not %s", SecretVariablePrefix, name)
		}
		secret, found := os.LookupEnv(name)
		if !found {
			return "", true, fmt.Errorf("the environment variable %s is not set", name)
		}
		return secret, true, nil
	}
	directory, relative, err := secretFilePath(name)
	if err != nil {
		return "", true, err
	}
	// The file is opened through a handle on the directory, which refuses any
	// path or link that leads out of it as the file is opened. Checking first and
	// reading after would leave a gap in which a link could be swapped.
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", true, fmt.Errorf("the secrets directory cannot be opened: %w", err)
	}
	defer root.Close()
	data, err := root.ReadFile(relative)
	if err != nil {
		return "", true, fmt.Errorf("the file %s cannot be read: %w", name, err)
	}
	// Files written by an editor or a secret mount often end in a newline.
	return strings.TrimRight(string(data), "\r\n"), true, nil
}

// secretFilePath splits name into the secrets directory (with its own links
// resolved) and the path of the file below it. A name outside the directory is
// refused before the file system is asked about it; links below the directory
// are dealt with when the file is opened.
func secretFilePath(name string) (directory, relative string, err error) {
	dir := strings.TrimSpace(os.Getenv(secretDirVariable))
	if dir == "" {
		dir = defaultSecretDir
	}
	outside := fmt.Errorf("only files under %s can be referred to, not %s", dir, name)
	if !within(filepath.Clean(name), filepath.Clean(dir)) {
		return "", "", outside
	}
	relative, err = filepath.Rel(filepath.Clean(dir), filepath.Clean(name))
	if err != nil {
		return "", "", outside
	}
	directory, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", errors.Join(outside, err)
	}
	return directory, relative, nil
}

// within reports whether path lies below dir.
func within(path, dir string) bool {
	relative, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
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
