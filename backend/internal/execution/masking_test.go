package execution

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/platform"
	"github.com/babelsuite/babelsuite/internal/profiles"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/suites"
)

func TestSecretMasker(t *testing.T) {
	masker := newSecretMasker([]string{"abc", "hunter2-token", "hunter2", "-----BEGIN KEY-----\r\nMIIEvQIBADAN\n-----END KEY-----"})
	for in, want := range map[string]string{
		"a short value like abc is left alone": "a short value like abc is left alone",
		"token=hunter2-token!":                 "token=********!",
		"password hunter2 and hunter2":         "password ******** and ********",
		"  MIIEvQIBADAN":                       "  ********",
		"-----END KEY-----":                    "********",
	} {
		if got := masker.mask(in); got != want {
			t.Errorf("mask(%q) = %q, want %q", in, got, want)
		}
	}
	if got := newSecretMasker([]string{"", "ab"}); got != nil {
		t.Error("nothing to mask needs no masker")
	}
	var none *secretMasker
	if err := errors.New("x"); none.mask("hunter2") != "hunter2" || none.maskError(err) != err {
		t.Error("no masker must change nothing")
	}
}

// leakBackend does what a careless test does with what it was given: prints it,
// writes it into a report and fails with it.
type leakBackend struct{ reportBackend }

func (b *leakBackend) Run(_ context.Context, step runner.StepSpec, emit func(logstream.Line)) error {
	token := step.Env["API_TOKEN"]
	if step.Redact == nil || step.Redact(token) != maskedSecret {
		return errors.New("the step was not given the run's redaction")
	}
	emit(logstream.Line{Text: "connecting with " + token})
	step.OnArtifact(runner.ArtifactResult{Export: "r.xml", Files: []runner.ArtifactFile{{
		Path: "r.xml", Content: []byte(`<testsuite tests="1"><testcase name="` + token + `"/></testsuite>`),
	}}})
	return errors.New("server refused " + token)
}

func TestNothingAStepRecordsShowsASecret(t *testing.T) {
	const secret = "s3cr3t-token-value"
	service := NewService(suites.NewWorkspaceService())
	defer service.Close()

	node := topologyNode{ID: "tests", Name: "tests", Kind: "test", Variant: "test.run", ArtifactExports: []suites.ArtifactExport{junitExport("r.xml")}}
	service.mu.Lock()
	service.executions["run-leak"] = &executionState{
		record:     ExecutionRecord{ID: "run-leak", Status: "Running"},
		runtime:    executionRuntimeOverlay{SecretEnv: map[string]string{"API_TOKEN": secret}},
		masker:     newSecretMasker([]string{secret}),
		stepStatus: map[string]string{"tests": "pending"},
		total:      1,
	}
	service.mu.Unlock()
	service.logs.Open("run-leak")

	suite := &suites.Definition{ID: "leak-suite", Title: "Leak Suite", Topology: []suites.TopologyNode{{ID: "tests"}}}
	err := service.runNode(context.Background(), "run-leak", suite, "local.yaml", &leakBackend{}, node)
	if err == nil || !strings.Contains(err.Error(), secret) {
		t.Fatalf("the step should have failed with its own error, got %v", err)
	}

	record, err := service.GetExecution("run-leak", "")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := service.SnapshotLogs("run-leak", "")
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	terminal := service.executions["run-leak"].terminalErr
	service.mu.Unlock()
	if terminal == nil || strings.Contains(terminal.Error(), secret) {
		t.Errorf("the run's error = %v", terminal)
	}
	for what, value := range map[string]any{"the record": record, "the logs": lines} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Errorf("%s shows the secret: %s", what, data)
		}
		if !strings.Contains(string(data), maskedSecret) {
			t.Errorf("%s shows no mask, so nothing was recorded there: %s", what, data)
		}
	}
	if len(record.Artifacts) == 0 || !strings.Contains(record.Artifacts[0].Content, maskedSecret) {
		t.Errorf("the report was not masked: %+v", record.Artifacts)
	}
}

// A whole run: a value from a sensitive global override that the suite writes
// into a message reaches neither the events, the logs nor the view of the suite.
func TestARunMasksASensitiveValueTheSuiteUses(t *testing.T) {
	const secret = "override-s3cr3t"
	source := staticSuiteSource{items: map[string]suites.Definition{"mask-suite": {
		ID: "mask-suite", Title: "Mask Suite", Repository: "localhost:5000/testing/mask-suite",
		SuiteStar: `note = log.info("token is " + env.get("API_TOKEN"), name="note")
`,
		Profiles: []suites.ProfileOption{{FileName: "local.yaml", Label: "Local", Default: true}},
	}}}
	service := NewServiceWithPlatform(profiles.NewService(source, profiles.NewMemoryStore()), stubPlatformSource{settings: &platform.PlatformSettings{
		Mode:   "local",
		Agents: []platform.ExecutionAgent{{AgentID: "local-docker", Name: "Local", Type: "local", Enabled: true, Default: true}},
		Secrets: platform.SecretsConfig{GlobalOverrides: []platform.GlobalOverride{{Key: "API_TOKEN", Value: secret, Sensitive: true}}},
	}})
	defer service.Close()

	execution, err := service.CreateExecution(context.Background(), CreateRequest{SuiteID: "mask-suite"})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}
	waitForExecutionTerminal(t, service, execution.ID)

	record, err := service.GetExecution(execution.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := service.SnapshotLogs(execution.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	var recorded strings.Builder
	for _, event := range record.Events {
		recorded.WriteString(event.Text + "\n")
	}
	for _, line := range lines {
		recorded.WriteString(line.Text + "\n")
	}
	for _, node := range record.Suite.Topology {
		recorded.WriteString(node.Message + "\n")
	}
	if strings.Contains(recorded.String(), secret) {
		t.Fatalf("the run shows the secret:\n%s", recorded.String())
	}
	if !strings.Contains(recorded.String(), "token is "+maskedSecret) {
		t.Fatalf("status %s; the masked message is missing:\n%s", record.Status, recorded.String())
	}
}

func TestResolvedSecretRefsAreMasked(t *testing.T) {
	t.Setenv("BABELSUITE_SECRET_DB_PASSWORD", "from-the-environment")
	profileService, _ := servicesSuite(t, "checkout = test.run(name=\"checkout\", image=\"busybox\")\n",
		"secretRefs:\n  - key: DB_PASSWORD\n    provider: Local\n    ref: db/password\n")
	service := NewServiceWithPlatform(profileService, stubPlatformSource{settings: &platform.PlatformSettings{
		Registries: []platform.OCIRegistry{{RegistryID: "zot", Secret: "registry-s3cret"}},
	}})
	defer service.Close()

	overlay, err := service.resolveExecutionRuntimeOverlay(context.Background(), "services-suite", "typo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	got := newSecretMasker(overlay.Secrets).mask("from-the-environment registry-s3cret")
	if got != maskedSecret+" "+maskedSecret {
		t.Fatalf("mask = %q from secrets %q", got, overlay.Secrets)
	}
}
