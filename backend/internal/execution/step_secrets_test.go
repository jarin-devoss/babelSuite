package execution

import (
	"context"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/platform"
)

// A secret under services.<step> reaches that step's container and no other,
// and is hidden in what the run records like any secret.
func TestAStepSecretReachesOnlyItsStep(t *testing.T) {
	t.Setenv("BABELSUITE_SECRET_SIGNING_KEY", "only-for-the-api")
	t.Setenv("BABELSUITE_SECRET_SHARED_TOKEN", "for-every-container")
	profileService, _ := servicesSuite(t, `api = service.run(name="api", image="busybox")
tests = test.run(name="tests", image="busybox", after=[api])
`, `secretRefs:
  - key: SHARED_TOKEN
    provider: Local
    ref: shared
services:
  api:
    secretRefs:
      - key: SIGNING_KEY
        provider: Local
        ref: signing
`)
	service := NewServiceWithPlatform(profileService, stubPlatformSource{settings: &platform.PlatformSettings{}})
	defer service.Close()

	overlay, err := service.resolveExecutionRuntimeOverlay(context.Background(), "services-suite", "typo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.executions["run"] = &executionState{runtime: overlay}
	service.mu.Unlock()

	api := service.resolveNodeRuntimeEnv("run", topologyNode{ID: "api", Name: "api"})
	other := service.resolveNodeRuntimeEnv("run", topologyNode{ID: "tests", Name: "tests"})
	if api["SIGNING_KEY"] != "only-for-the-api" || api["SHARED_TOKEN"] != "for-every-container" {
		t.Errorf("api was given %v", api)
	}
	if value, ok := other["SIGNING_KEY"]; ok {
		t.Errorf("tests was given the api's secret: %q", value)
	}
	if other["SHARED_TOKEN"] != "for-every-container" {
		t.Errorf("a top-level secret must still reach every container: %v", other)
	}
	if got := newSecretMasker(overlay.Secrets).mask("only-for-the-api"); got != maskedSecret {
		t.Errorf("a step secret is not masked: %q", got)
	}
}

// A child profile adds to and overrides its parent's step secrets by key.
func TestStepSecretsMergeByKey(t *testing.T) {
	parent, err := parseManagedProfileYAML("services:\n  api:\n    secretRefs:\n      - {key: A, provider: Local, ref: parent-a}\n      - {key: B, provider: Local, ref: parent-b}\n")
	if err != nil {
		t.Fatal(err)
	}
	child, err := parseManagedProfileYAML("services:\n  api:\n    secretRefs:\n      - {key: B, provider: Local, ref: child-b}\n")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ref := range mergeServiceSpecs(parent.Services, child.Services)["api"].SecretRefs {
		got = append(got, ref.Key+"="+ref.Ref)
	}
	if want := "A=parent-a B=child-b"; strings.Join(got, " ") != want {
		t.Fatalf("refs = %v, want %s", got, want)
	}
}

// A name under services: that only holds secrets is still checked.
func TestAStepSecretOnAMisspelledStepStopsTheRun(t *testing.T) {
	profileService, _ := servicesSuite(t, `checkout = test.run(name="checkout", image="busybox", commands=["true"])
`, "services:\n  chekout:\n    secretRefs:\n      - {key: A, provider: Local, ref: a}\n")
	service := NewService(profileService)
	defer service.Close()

	execution, err := service.CreateExecution(context.Background(), CreateRequest{SuiteID: "services-suite", Profile: "typo.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	waitForExecutionTerminal(t, service, execution.ID)
	record, err := service.GetExecution(execution.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	for _, event := range record.Events {
		log.WriteString(event.Text + "\n")
	}
	if record.Status != "Failed" || !strings.Contains(log.String(), "services.chekout names no step") {
		t.Fatalf("status %s; events:\n%s", record.Status, log.String())
	}
}
