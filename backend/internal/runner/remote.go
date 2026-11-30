package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// remoteLeaseTTL is the least time an agent may go without renewing a step's
// lease before the control plane counts it dead. The queue's 8s suits a step
// in this process; an agent on another machine can be silent longer than that
// for no fault of the step's, behind a NAT or on a VM the host briefly stops
// scheduling.
const remoteLeaseTTL = time.Minute

type RemoteConfig struct {
	BackendConfig
	BaseURL    string
	Dispatcher agent.Dispatcher
	// Capacity reports the steps the backend's agent runs at once, as it
	// declared at registration. Nil is no limit.
	Capacity func() int
	// Secret is the agent's shared secret, which its own HTTP API — the
	// inventory the Environments page reads — requires as a Bearer token.
	Secret string
}

type Remote struct {
	config     BackendConfig
	baseURL    string
	dispatcher agent.Dispatcher
	capacity   func() int
	secret     string
}

func NewRemote(config RemoteConfig) *Remote {
	backendConfig := normalizeBackendConfig(config.BackendConfig, "remote", "Remote Agent", "remote")
	dispatcher := config.Dispatcher
	if dispatcher == nil {
		dispatcher = agent.NewHTTPDispatcher(config.BaseURL, nil, "")
	}
	return &Remote{
		config:     backendConfig,
		baseURL:    config.BaseURL,
		dispatcher: dispatcher,
		capacity:   config.Capacity,
		secret:     config.Secret,
	}
}

// SetupExecution has nothing to prepare here: the agent sets up the
// execution's network on its own host when its first step arrives.
func (r *Remote) SetupExecution(context.Context, string) error { return nil }

// DestroyExecution tells the agent to remove what the execution left on its
// host, through the dispatcher's release job when it has one.
func (r *Remote) DestroyExecution(_ context.Context, executionID string) error {
	if releaser, ok := r.dispatcher.(interface{ Release(string) }); ok {
		releaser.Release(executionID)
	}
	return nil
}

// Capacity is what the backend's registered agents declared they run at once.
func (r *Remote) Capacity() int {
	if r.capacity == nil {
		return 0
	}
	return r.capacity()
}

func (r *Remote) ID() string {
	return r.config.ID
}

func (r *Remote) Label() string {
	return r.config.Label
}

func (r *Remote) Kind() string {
	return r.config.Kind
}

func (r *Remote) IsAvailable(ctx context.Context) bool {
	if r.dispatcher == nil {
		return false
	}
	return r.dispatcher.IsAvailable(ctx)
}

func (r *Remote) Run(ctx context.Context, step StepSpec, emit func(logstream.Line)) (err error) {
	spanCtx, span := startStepSpan(ctx, step, "remote")
	defer func() { finishStepSpan(spanCtx, span, step, err) }()
	ctx = spanCtx

	if r.dispatcher == nil {
		return fmt.Errorf("remote backend %q is missing a dispatcher", r.config.ID)
	}

	// Only steps that run a container go to the agent. Log, plugin, security,
	// traffic and mock steps run in the control plane, against the suite's
	// sidecar and plugin registry, exactly as on the local and Kubernetes
	// backends; sent to an agent they had neither, and a plugin step crashed
	// the agent outright.
	var capturedMu sync.Mutex
	capturedLogs := make([]string, 0, 8)
	emitLine := func(entry logstream.Line) {
		if text := strings.TrimSpace(entry.Text); text != "" {
			capturedMu.Lock()
			capturedLogs = append(capturedLogs, text)
			capturedMu.Unlock()
		}
		emit(entry)
	}
	snapshotLogs := func() []string {
		capturedMu.Lock()
		defer capturedMu.Unlock()
		return append([]string(nil), capturedLogs...)
	}
	if step.Node.Kind == "log" {
		emitLogStep(step, emitLine)
		return nil
	}
	if handled, err := runInProcessStep(ctx, step, emitLine, snapshotLogs); handled {
		return err
	}
	if !stepRequiresContainer(step) {
		return runSimulatedStep(ctx, step, emitLine, snapshotLogs)
	}

	emit(line(step, "info", fmt.Sprintf("[%s] Forwarding the step to the remote worker at %s.", step.Node.Name, r.baseURL)))
	// Filled in as the dispatcher's onArtifact calls back with what the agent
	// reported, one export at a time; whatever is left once Dispatch returns
	// is an export the agent never reported, which is the only case that
	// still needs the "not collected" fallback below.
	reported := make(map[string]bool, len(step.ArtifactExports))
	onArtifact := func(result agent.ArtifactResult) {
		reported[result.Export] = true
		deliverArtifacts(step, []ArtifactResult{artifactResultFromAgent(result)})
	}
	err = r.dispatcher.Dispatch(ctx, agent.StepRequest{
		ExecutionID:      step.ExecutionID,
		SuiteID:          step.SuiteID,
		SuiteTitle:       step.SuiteTitle,
		SuiteRepository:  step.SuiteRepository,
		Profile:          step.Profile,
		RuntimeProfile:   step.RuntimeProfile,
		Env:              cloneRunnerMap(step.Env),
		Headers:          cloneRunnerMap(step.Headers),
		Trigger:          step.Trigger,
		BackendID:        step.BackendID,
		BackendKind:      step.BackendKind,
		BackendLabel:     step.BackendLabel,
		SourceSuiteID:    step.SourceSuiteID,
		SourceSuiteTitle: step.SourceSuiteTitle,
		SourceRepository: step.SourceRepository,
		SourceVersion:    step.SourceVersion,
		ResolvedRef:      step.ResolvedRef,
		Digest:           step.Digest,
		DependencyAlias:  step.DependencyAlias,
		StepIndex:        step.StepIndex,
		TotalSteps:       step.TotalSteps,
		LeaseTTL:         max(step.LeaseTTL, remoteLeaseTTL),
		Load:             cloneRunnerLoadSpec(step.Load),
		Evaluation:       cloneRunnerEvaluation(step.Evaluation),
		OnFailure:        append([]string{}, step.OnFailure...),
		ArtifactExports:  cloneRunnerArtifactExports(step.ArtifactExports),
		Node: agent.StepNode{
			ID:          step.Node.ID,
			Name:        step.Node.Name,
			Kind:        step.Node.Kind,
			Variant:     step.Node.Variant,
			DependsOn:   append([]string{}, step.Node.DependsOn...),
			Image:       step.Node.Image,
			File:        step.Node.File,
			Commands:    append([]string{}, step.Node.Commands...),
			FileContent: step.Node.FileContent,
			Message:     step.Node.Message,
			Devices:     append([]string{}, step.Node.Devices...),
			MemoryBytes: step.Node.MemoryBytes,
			MilliCPU:    step.Node.MilliCPU,
		},
		GatewayURL:     step.GatewayURL,
		GatewayURLs:    append([]string{}, step.GatewayURLs...),
		NetworkAliases: append([]string{}, step.NetworkAliases...),
	}, emit, onArtifact)
	// An agent that supports reports has already delivered one result per
	// export, through onArtifact above, as Dispatch ran. Anything still
	// missing here is an export the agent never reported — an older agent
	// that does not collect them at all, or one that genuinely found nothing
	// — so it is reported the same way a backend with no files to read
	// always has been.
	var missing []ArtifactExport
	for _, export := range step.ArtifactExports {
		if !reported[strings.TrimSpace(export.Path)] {
			missing = append(missing, export)
		}
	}
	if len(missing) > 0 {
		deliverArtifacts(step, notCollectedResults(missing, "the agent did not report this export"))
	}
	return err
}

// artifactResultFromAgent turns an agent's report of one export into the same
// shape the local backend delivers, so a remote step's reports are masked,
// summarised and gated exactly the way a local one's are.
func artifactResultFromAgent(result agent.ArtifactResult) ArtifactResult {
	out := ArtifactResult{
		Export:       result.Export,
		Missing:      result.Missing,
		NotCollected: result.NotCollected,
	}
	if result.Err != "" {
		out.Err = errors.New(result.Err)
	}
	for _, file := range result.Files {
		out.Files = append(out.Files, ArtifactFile{
			Path:      file.Path,
			Content:   file.Content,
			Truncated: file.Truncated,
		})
	}
	return out
}

func cloneRunnerMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}

	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cloneRunnerArtifactExports(input []ArtifactExport) []agent.ArtifactExport {
	if len(input) == 0 {
		return nil
	}

	output := make([]agent.ArtifactExport, len(input))
	for index, item := range input {
		output[index] = agent.ArtifactExport{
			Path:   item.Path,
			Name:   item.Name,
			On:     item.On,
			Format: item.Format,

			NotEnforced: item.NotEnforced,
		}
	}
	return output
}

func cloneRunnerLoadSpec(input *suites.LoadSpec) *suites.LoadSpec {
	if input == nil {
		return nil
	}

	output := *input
	output.Users = make([]suites.LoadUser, len(input.Users))
	for userIndex, user := range input.Users {
		output.Users[userIndex] = user
		output.Users[userIndex].Tasks = make([]suites.LoadTask, len(user.Tasks))
		for taskIndex, task := range user.Tasks {
			output.Users[userIndex].Tasks[taskIndex] = task
			output.Users[userIndex].Tasks[taskIndex].Checks = append([]suites.LoadThreshold{}, task.Checks...)
			output.Users[userIndex].Tasks[taskIndex].Request.Headers = cloneRunnerMap(task.Request.Headers)
			output.Users[userIndex].Tasks[taskIndex].Request.Checks = append([]suites.LoadThreshold{}, task.Request.Checks...)
		}
	}
	output.Stages = append([]suites.LoadStage{}, input.Stages...)
	output.Thresholds = append([]suites.LoadThreshold{}, input.Thresholds...)
	return &output
}

func cloneRunnerEvaluation(input *suites.StepEvaluation) *suites.StepEvaluation {
	if input == nil {
		return nil
	}

	output := *input
	output.ExpectLogs = append([]string{}, input.ExpectLogs...)
	output.FailOnLogs = append([]string{}, input.FailOnLogs...)
	if input.ExpectExit != nil {
		value := *input.ExpectExit
		output.ExpectExit = &value
	}
	return &output
}
