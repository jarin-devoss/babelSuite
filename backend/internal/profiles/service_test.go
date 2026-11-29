package profiles

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/examplefs"
	"github.com/babelsuite/babelsuite/internal/suites"
)

func TestServiceExposesSuiteScopedLaunchProfiles(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), NewMemoryStore())

	paymentSuite, err := service.Get("payment-suite")
	if err != nil {
		t.Fatalf("get payment suite: %v", err)
	}
	if len(paymentSuite.Profiles) != 3 {
		t.Fatalf("expected 3 launchable payment profiles, got %d", len(paymentSuite.Profiles))
	}
	if containsProfile(paymentSuite.Profiles, "perf.yaml") {
		t.Fatal("did not expect fleet profile to appear in payment suite")
	}
	if !containsProfile(paymentSuite.Profiles, "year.yaml") {
		t.Fatal("expected payment suite to expose year.yaml")
	}
}

func TestServiceCreatesProfileAndSetsDefault(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), NewMemoryStore())

	created, err := service.CreateProfile("payment-suite", UpsertRequest{
		Name:        "Holiday Freeze",
		FileName:    "holiday.yaml",
		Description: "Freeze routing for end-of-quarter reconciliation.",
		Scope:       "Staging",
		YAML:        "env:\n  LEDGER_PERIOD: holiday\nservices:\n  workerReplicaCount: 2\n",
		SecretRefs: []SecretReference{
			{Key: "FREEZE_TOKEN", Provider: "Vault", Ref: "kv/payment-suite/holiday-freeze-token"},
		},
		ExtendsID: "base",
	})
	if err != nil {
		t.Fatalf("create profile: %v", err)
	}
	if !suiteContainsProfile(created, "holiday.yaml") {
		t.Fatal("expected holiday.yaml to be persisted")
	}

	holidayID := findProfileID(created, "holiday.yaml")
	updated, err := service.SetDefaultProfile("payment-suite", holidayID)
	if err != nil {
		t.Fatalf("set default profile: %v", err)
	}
	if updated.DefaultProfileFileName != "holiday.yaml" {
		t.Fatalf("expected holiday.yaml to become default, got %q", updated.DefaultProfileFileName)
	}
}

func TestServiceExtractsSecretRefsFromManagedProfileYAML(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), NewMemoryStore())

	created, err := service.CreateProfile("payment-suite", UpsertRequest{
		Name:        "Direct YAML",
		FileName:    "direct-yaml.yaml",
		Description: "Inline secret refs live in the YAML body.",
		Scope:       "Staging",
		YAML: `secretRefs:
  - key: API_TOKEN
    provider: Vault
    ref: kv/payment-suite/direct-yaml-token
env:
  LOG_LEVEL: debug`,
	})
	if err != nil {
		t.Fatalf("create profile: %v", err)
	}

	record := findProfileRecordByFileName(created, "direct-yaml.yaml")
	if record == nil {
		t.Fatal("expected direct-yaml.yaml to be returned")
		return
	}
	if len(record.SecretRefs) != 1 {
		t.Fatalf("expected 1 secret ref extracted from yaml, got %d", len(record.SecretRefs))
	}
	if got := record.SecretRefs[0]; got.Key != "API_TOKEN" || got.Provider != "Vault" || got.Ref != "kv/payment-suite/direct-yaml-token" {
		t.Fatalf("unexpected extracted secret ref: %#v", got)
	}
}

func TestServicePreventsDeletingBaseProfile(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), NewMemoryStore())

	_, err := service.DeleteProfile("payment-suite", "base")
	if err == nil {
		t.Fatal("expected deleting base profile to fail")
	}
}

func TestServiceLoadsWorkspaceProfilesWhenDemoDisabled(t *testing.T) {
	configureProfilesExamplesRoot(t)

	service := NewService(suites.NewWorkspaceService(), NewMemoryStore())
	paymentSuite, err := service.Get("payment-suite")
	if err != nil {
		t.Fatalf("get payment suite: %v", err)
	}
	if len(paymentSuite.Profiles) == 0 {
		t.Fatal("expected workspace launch profiles when demo is disabled")
	}

	profilesPayload, err := service.GetSuiteProfiles("identity-broker")
	if err != nil {
		t.Fatalf("get suite profiles: %v", err)
	}
	if !suiteContainsProfile(profilesPayload, "local.yaml") {
		t.Fatal("expected local.yaml in workspace-backed profiles")
	}
	canary := findProfileRecordByFileName(profilesPayload, "canary.yaml")
	if canary == nil {
		t.Fatal("expected canary.yaml in workspace-backed profiles")
		return
	}
	// The canary key belongs to one step, so it is not among the run's secrets:
	// those reach every container.
	if len(canary.SecretRefs) != 0 {
		t.Fatalf("canary.yaml's step secret became a run-wide one: %#v", canary.SecretRefs)
	}
	if !strings.Contains(canary.YAML, "kv/identity-broker/canary-jwt-key") {
		t.Fatalf("canary.yaml lost its secret reference:\n%s", canary.YAML)
	}
}

func containsProfile(profiles []suites.ProfileOption, fileName string) bool {
	for _, profile := range profiles {
		if profile.FileName == fileName {
			return true
		}
	}
	return false
}

func suiteContainsProfile(payload *SuiteProfiles, fileName string) bool {
	for _, profile := range payload.Profiles {
		if profile.FileName == fileName {
			return true
		}
	}
	return false
}

func findProfileID(payload *SuiteProfiles, fileName string) string {
	for _, profile := range payload.Profiles {
		if profile.FileName == fileName {
			return profile.ID
		}
	}
	return ""
}

func findProfileRecordByFileName(payload *SuiteProfiles, fileName string) *Record {
	for index := range payload.Profiles {
		if payload.Profiles[index].FileName == fileName {
			return &payload.Profiles[index]
		}
	}
	return nil
}

func configureProfilesExamplesRoot(t *testing.T) {
	t.Helper()

	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve current file")
	}

	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(currentFile), "..", "..", ".."))
	t.Setenv(examplefs.RootEnvVar, filepath.Join(repoRoot, "examples"))
}

func TestValidateNetworkMode(t *testing.T) {
	for mode, ok := range map[string]bool{"": true, "execution": true, "Execution": true, "host": false, "none": false} {
		if err := ValidateNetworkMode(mode); (err == nil) != ok {
			t.Errorf("ValidateNetworkMode(%q) = %v, want ok=%v", mode, err, ok)
		}
	}
}
