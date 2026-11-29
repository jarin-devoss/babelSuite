package profiles

import (
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites"
)

func TestSavingAProfileRefusesAnIncompleteStepSecret(t *testing.T) {
	for label, yaml := range map[string]string{
		"no provider": "services:\n  api:\n    secretRefs:\n      - {key: A, ref: a}\n",
		"no ref":      "services:\n  api:\n    secretRefs:\n      - {key: A, provider: Local}\n",
		"no key":      "services:\n  api:\n    secretRefs:\n      - {provider: Local, ref: a}\n",
	} {
		service := NewService(suites.NewWorkspaceService(), NewMemoryStore())
		_, err := service.CreateProfile("payment-suite", UpsertRequest{
			Name: "Bad", FileName: "bad.yaml", Description: "test", Scope: "Local", YAML: yaml, ExtendsID: "local",
		})
		if err == nil || !strings.Contains(err.Error(), "Secret references need a key, provider, and reference") {
			t.Errorf("%s: err = %v", label, err)
		}
	}
}
