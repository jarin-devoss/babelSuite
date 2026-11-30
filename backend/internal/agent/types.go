package agent

import (
	"context"
	"time"

	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/suites"
)

type StepNode struct {
	ID          string   `json:"id" yaml:"id"`
	Name        string   `json:"name" yaml:"name"`
	Kind        string   `json:"kind" yaml:"kind"`
	Variant     string   `json:"variant,omitempty" yaml:"variant,omitempty"`
	DependsOn   []string `json:"dependsOn" yaml:"dependsOn"`
	Image       string   `json:"image,omitempty" yaml:"image,omitempty"`
	File        string   `json:"file,omitempty" yaml:"file,omitempty"`
	Commands    []string `json:"commands,omitempty" yaml:"commands,omitempty"`
	FileContent string   `json:"fileContent,omitempty" yaml:"fileContent,omitempty"`
	Message     string   `json:"message,omitempty" yaml:"message,omitempty"`
	Devices     []string `json:"devices,omitempty" yaml:"devices,omitempty"`
	// The profile's memory and cpu limits for the step, so a remote agent
	// applies the same ceilings the local backend does.
	MemoryBytes int64 `json:"memoryBytes,omitempty" yaml:"memoryBytes,omitempty"`
	MilliCPU    int64 `json:"milliCpu,omitempty" yaml:"milliCpu,omitempty"`
}

type ArtifactExport struct {
	Path        string `json:"path" yaml:"path"`
	Name        string `json:"name,omitempty" yaml:"name,omitempty"`
	On          string `json:"on,omitempty" yaml:"on,omitempty"`
	Format      string `json:"format,omitempty" yaml:"format,omitempty"`
	NotEnforced bool   `json:"notEnforced,omitempty" yaml:"notEnforced,omitempty"`
}

// ArtifactFile is one file an agent's step found for a declared export.
type ArtifactFile struct {
	Path      string `json:"path"`
	Content   []byte `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ArtifactResult is what an agent found for one declared export, reported
// back over ReportArtifact — the same shape runner.ArtifactResult carries
// in process for the local backend; Err is its error as a string, since this
// crosses the wire.
type ArtifactResult struct {
	Export       string         `json:"export"`
	Files        []ArtifactFile `json:"files,omitempty"`
	Missing      bool           `json:"missing,omitempty"`
	Err          string         `json:"err,omitempty"`
	NotCollected string         `json:"notCollected,omitempty"`
}

// maxArtifactFileBytes and maxStepArtifactBytes mirror the same limits in
// internal/runner (runner.MaxArtifactBytes, runner.MaxStepArtifactBytes):
// applied again here because an agent's host runs an untrusted step, and this
// package cannot import runner (runner imports agent).
const (
	maxArtifactFileBytes = 10 * 1024 * 1024
	maxStepArtifactBytes = 50 * 1024 * 1024
)

type StepRequest struct {
	JobID            string                 `json:"jobId" yaml:"jobId"`
	ExecutionID      string                 `json:"executionId" yaml:"executionId"`
	SuiteID          string                 `json:"suiteId" yaml:"suiteId"`
	SuiteTitle       string                 `json:"suiteTitle" yaml:"suiteTitle"`
	SuiteRepository  string                 `json:"suiteRepository,omitempty" yaml:"suiteRepository,omitempty"`
	Profile          string                 `json:"profile" yaml:"profile"`
	RuntimeProfile   string                 `json:"runtimeProfile,omitempty" yaml:"runtimeProfile,omitempty"`
	Env              map[string]string      `json:"env,omitempty" yaml:"env,omitempty"`
	Headers          map[string]string      `json:"headers,omitempty" yaml:"headers,omitempty"`
	Trigger          string                 `json:"trigger,omitempty" yaml:"trigger,omitempty"`
	BackendID        string                 `json:"backendId,omitempty" yaml:"backendId,omitempty"`
	BackendKind      string                 `json:"backendKind,omitempty" yaml:"backendKind,omitempty"`
	BackendLabel     string                 `json:"backendLabel,omitempty" yaml:"backendLabel,omitempty"`
	SourceSuiteID    string                 `json:"sourceSuiteId,omitempty" yaml:"sourceSuiteId,omitempty"`
	SourceSuiteTitle string                 `json:"sourceSuiteTitle,omitempty" yaml:"sourceSuiteTitle,omitempty"`
	SourceRepository string                 `json:"sourceRepository,omitempty" yaml:"sourceRepository,omitempty"`
	SourceVersion    string                 `json:"sourceVersion,omitempty" yaml:"sourceVersion,omitempty"`
	ResolvedRef      string                 `json:"resolvedRef,omitempty" yaml:"resolvedRef,omitempty"`
	Digest           string                 `json:"digest,omitempty" yaml:"digest,omitempty"`
	DependencyAlias  string                 `json:"dependencyAlias,omitempty" yaml:"dependencyAlias,omitempty"`
	StepIndex        int                    `json:"stepIndex,omitempty" yaml:"stepIndex,omitempty"`
	TotalSteps       int                    `json:"totalSteps,omitempty" yaml:"totalSteps,omitempty"`
	LeaseTTL         time.Duration          `json:"leaseTtl,omitempty" yaml:"leaseTtl,omitempty"`
	Load             *suites.LoadSpec       `json:"traffic,omitempty" yaml:"traffic,omitempty"`
	Evaluation       *suites.StepEvaluation `json:"evaluation,omitempty" yaml:"evaluation,omitempty"`
	OnFailure        []string               `json:"onFailure,omitempty" yaml:"onFailure,omitempty"`
	ArtifactExports  []ArtifactExport       `json:"artifactExports,omitempty" yaml:"artifactExports,omitempty"`
	Node             StepNode               `json:"node" yaml:"node"`
	// The suite sidecar's address as the control plane sees it; the agent
	// replaces its loopback host with the host it reaches the control plane by,
	// before handing it to the step. The sidecar listens on loopback only, so
	// this reaches it where that host does too: a VM behind NAT (10.0.2.2), or
	// Docker Desktop's host.docker.internal. Across a network it does not.
	GatewayURL  string   `json:"gatewayUrl,omitempty" yaml:"gatewayUrl,omitempty"`
	GatewayURLs []string `json:"gatewayUrls,omitempty" yaml:"gatewayUrls,omitempty"`
	// The hostnames the step answers to on the execution network, as the
	// control plane resolved them across the composed suites: two suites can
	// each declare a "db", and only one of them may take the bare name.
	NetworkAliases []string `json:"networkAliases,omitempty" yaml:"networkAliases,omitempty"`
}

type StreamMessage struct {
	Type  string          `json:"type"`
	JobID string          `json:"jobId,omitempty"`
	Line  *logstream.Line `json:"line,omitempty"`
	Error string          `json:"error,omitempty"`
}

type Info struct {
	AgentID         string    `json:"agentId"`
	Name            string    `json:"name"`
	HostURL         string    `json:"hostUrl,omitempty"`
	Status          string    `json:"status"`
	Capabilities    []string  `json:"capabilities,omitempty"`
	LastHeartbeatAt time.Time `json:"lastHeartbeatAt,omitempty"`
}

type RegisterRequest struct {
	AgentID      string   `json:"agentId"`
	Name         string   `json:"name"`
	HostURL      string   `json:"hostUrl"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Capacity is how many steps the agent runs at once, as it declares at
	// registration. Zero is read as 1.
	Capacity int `json:"capacity,omitempty"`
	// Force takes the id over from an agent that is still online. Without it a
	// registration from another host is refused, so a second agent started with
	// the same id by mistake cannot silently replace a working one.
	Force bool `json:"force,omitempty"`
}

type Registration struct {
	AgentID         string    `json:"agentId" yaml:"agentId"`
	Name            string    `json:"name" yaml:"name"`
	HostURL         string    `json:"hostUrl" yaml:"hostUrl"`
	Status          string    `json:"status" yaml:"status"`
	Capabilities    []string  `json:"capabilities,omitempty" yaml:"capabilities,omitempty"`
	RegisteredAt    time.Time `json:"registeredAt" yaml:"registeredAt"`
	LastHeartbeatAt time.Time `json:"lastHeartbeatAt" yaml:"lastHeartbeatAt"`
	// Capacity is the number of steps the agent declared it runs at once.
	Capacity int `json:"capacity,omitempty" yaml:"capacity,omitempty"`
}

// SlotCount is the agent's declared capacity, at least 1: an agent that
// registered before capacity existed runs one step at a time, as it did.
func (r Registration) SlotCount() int {
	if r.Capacity < 1 {
		return 1
	}
	return r.Capacity
}

// ReleaseKind marks the job a remote backend queues when an execution ends:
// the agent that claims it removes the execution's containers, detached
// services included, and its network from its own host. Steps are sent to
// agents one at a time, so without it nothing on the agent learns that a run
// is over.
const ReleaseKind = "release"

type AssignmentStatus string

const (
	AssignmentPending   AssignmentStatus = "pending"
	AssignmentRunning   AssignmentStatus = "running"
	AssignmentSucceeded AssignmentStatus = "succeeded"
	AssignmentFailed    AssignmentStatus = "failed"
	AssignmentCanceled  AssignmentStatus = "canceled"
)

type AssignmentSnapshot struct {
	Request         StepRequest      `json:"request"`
	Status          AssignmentStatus `json:"status"`
	ClaimedBy       string           `json:"claimedBy,omitempty"`
	CancelRequested bool             `json:"cancelRequested,omitempty"`
	LeaseDeadline   time.Time        `json:"leaseDeadline,omitempty"`
	Error           string           `json:"error,omitempty"`
	Completed       bool             `json:"completed,omitempty"`
}

type ClaimRequest struct {
	AgentID string `json:"agentId"`
}

type ClaimResponse struct {
	Assignment      *StepRequest `json:"assignment,omitempty"`
	PollAfterMillis int          `json:"pollAfterMillis,omitempty"`
}

type LeaseRequest struct {
	AgentID string `json:"agentId"`
}

type LeaseResponse struct {
	Status          AssignmentStatus `json:"status"`
	CancelRequested bool             `json:"cancelRequested"`
}

type StateReport struct {
	AgentID string `json:"agentId"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type LogReport struct {
	AgentID string         `json:"agentId"`
	Line    logstream.Line `json:"line"`
}

// ReportArtifactRequest is one agent's report of one declared export, sent
// before it tells the control plane the step is done.
type ReportArtifactRequest struct {
	AgentID string         `json:"agentId"`
	Result  ArtifactResult `json:"result"`
}

type CompleteRequest struct {
	AgentID string `json:"agentId"`
	Error   string `json:"error,omitempty"`
}

type Executor interface {
	Run(ctx context.Context, request StepRequest, emit func(logstream.Line)) error
}

type ExecutorFunc func(ctx context.Context, request StepRequest, emit func(logstream.Line)) error

func (fn ExecutorFunc) Run(ctx context.Context, request StepRequest, emit func(logstream.Line)) error {
	return fn(ctx, request, emit)
}

// Dispatcher sends a step to a remote worker and waits for it to finish.
// onArtifact, when the dispatcher's transport supports it, is called once per
// export the worker reported, before Dispatch returns; a transport that
// cannot carry reports back (HTTPDispatcher's push model) never calls it.
type Dispatcher interface {
	IsAvailable(ctx context.Context) bool
	Dispatch(ctx context.Context, request StepRequest, emit func(logstream.Line), onArtifact func(ArtifactResult)) error
}
