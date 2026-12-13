package execution

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/platform"
	"github.com/babelsuite/babelsuite/internal/queue"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/suites"
)

const (
	stepStatusPending = "pending"
	stepStatusRunning = "running"
	stepStatusHealthy = "healthy"
	stepStatusFailed  = "failed"
	stepStatusSkipped = "skipped"
)

var (
	ErrSuiteNotFound      = errors.New("suite not found")
	ErrProfileNotFound    = errors.New("profile not found")
	ErrProfileRuntime     = errors.New("profile runtime error")
	ErrExecutionNotFound  = errors.New("execution not found")
	ErrBackendNotFound    = errors.New("backend not found")
	ErrBackendUnavailable = errors.New("backend unavailable")
	// ErrNoTaggedBackend is a launch whose profile asks for agent tags that no
	// enabled backend carries.
	ErrNoTaggedBackend = errors.New("no backend carries the profile's agent tags")
	// ErrModeExcludesBackend is a launch the platform's deployment mode rules
	// out: the backend asked for, or the only one carrying the profile's tags,
	// is of a kind the mode does not use.
	ErrModeExcludesBackend = errors.New("deployment mode excludes the backend")
	ErrInvalidTopology     = errors.New("invalid suite topology")
)

type ProfileOption struct {
	FileName    string `json:"fileName"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Default     bool   `json:"default"`
}

type BackendOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Default     bool   `json:"default"`
	Available   bool   `json:"available"`
	// Capacity is how many steps the backend runs at once; 0 is no limit.
	Capacity int `json:"capacity"`
	// Tags are the agent's routing tags, matched against a profile's
	// agent.tags when a launch names no backend.
	Tags []string `json:"tags,omitempty"`
}

type LaunchSuite struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Repository  string          `json:"repository"`
	Description string          `json:"description"`
	Provider    string          `json:"provider"`
	Status      string          `json:"status"`
	Profiles    []ProfileOption `json:"profiles"`
	Backends    []BackendOption `json:"backends"`
}

type ExecutionSummary struct {
	ID         string    `json:"id"`
	SuiteID    string    `json:"suiteId"`
	SuiteTitle string    `json:"suiteTitle"`
	Profile    string    `json:"profile"`
	BackendID  string    `json:"backendId"`
	Backend    string    `json:"backend"`
	Trigger    string    `json:"trigger"`
	Status     string    `json:"status"`
	Duration   string    `json:"duration"`
	StartedAt  time.Time `json:"startedAt"`
}

type ExecutionSuite struct {
	ID                   string                      `json:"id"`
	Title                string                      `json:"title"`
	Repository           string                      `json:"repository"`
	SuiteStar            string                      `json:"suiteStar"`
	Profiles             []ProfileOption             `json:"profiles"`
	Folders              []suites.FolderEntry        `json:"folders"`
	SourceFiles          []suites.SourceFile         `json:"sourceFiles"`
	Topology             []suites.TopologyNode       `json:"topology,omitempty"`
	ResolvedDependencies []suites.ResolvedDependency `json:"resolvedDependencies,omitempty"`
	APISurfaces          []suites.APISurface         `json:"apiSurfaces"`
}

type ExecutionEvent struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Timestamp string `json:"timestamp"`
	Text      string `json:"text"`
	Status    string `json:"status"`
	Level     string `json:"level"`
}

type ExecutionTestSummary struct {
	Total           int     `json:"total"`
	Passed          int     `json:"passed"`
	Failures        int     `json:"failures"`
	Errors          int     `json:"errors"`
	Skipped         int     `json:"skipped"`
	DurationSeconds float64 `json:"durationSeconds,omitempty"`
}

type ExecutionCoverageSummary struct {
	LineRate        float64 `json:"lineRate,omitempty"`
	BranchRate      float64 `json:"branchRate,omitempty"`
	LinesCovered    int     `json:"linesCovered,omitempty"`
	LinesValid      int     `json:"linesValid,omitempty"`
	BranchesCovered int     `json:"branchesCovered,omitempty"`
	BranchesValid   int     `json:"branchesValid,omitempty"`
}

type ExecutionArtifact struct {
	ID       string `json:"id"`
	StepID   string `json:"stepId"`
	StepName string `json:"stepName"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	On       string `json:"on,omitempty"`
	Format   string `json:"format,omitempty"`
	// Status says what became of the export: collected, missing, empty,
	// invalid, truncated, unreadable or not_collected. The summaries below
	// are set only when it is collected.
	Status string `json:"status"`
	// Problem is one line on why the status is not collected, or a note on a
	// collected report whose own counts disagree.
	Problem string `json:"problem,omitempty"`
	// Files lists the files a glob export matched.
	Files           []string                  `json:"files,omitempty"`
	Content         string                    `json:"content,omitempty"`
	TestSummary     *ExecutionTestSummary     `json:"testSummary,omitempty"`
	CoverageSummary *ExecutionCoverageSummary `json:"coverageSummary,omitempty"`
}

type ExecutionRecord struct {
	ID        string              `json:"id"`
	Suite     ExecutionSuite      `json:"suite"`
	Profile   string              `json:"profile"`
	BackendID string              `json:"backendId"`
	Backend   string              `json:"backend"`
	Trigger   string              `json:"trigger"`
	Status    string              `json:"status"`
	Duration  string              `json:"duration"`
	StartedAt time.Time           `json:"startedAt"`
	UpdatedAt time.Time           `json:"updatedAt"`
	Author    string              `json:"author"`
	Commit    string              `json:"commit"`
	Branch    string              `json:"branch"`
	Message   string              `json:"message"`
	Events    []ExecutionEvent    `json:"events"`
	Artifacts []ExecutionArtifact `json:"artifacts,omitempty"`

	// WorkspaceID, OwnerInstance and LeaseUntil are kept with the record so a
	// restarted control plane knows whose execution it is and whether the one
	// that ran it is still alive. They are not shown to clients.
	WorkspaceID   string     `json:"workspaceId,omitempty"`
	OwnerInstance string     `json:"ownerInstance,omitempty"`
	LeaseUntil    *time.Time `json:"leaseUntil,omitempty"`
}

type CreateRequest struct {
	SuiteID     string `json:"suiteId"`
	Profile     string `json:"profile"`
	Backend     string `json:"backend,omitempty"`
	WorkspaceID string `json:"-"`
	// Trigger says what started the run when no person did, such as a schedule.
	Trigger string `json:"-"`
}

type StepSnapshot struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	DependsOn []string `json:"dependsOn"`
	Level     int      `json:"level"`
}

type Snapshot struct {
	ID            string         `json:"id"`
	SuiteID       string         `json:"suiteId"`
	SuiteTitle    string         `json:"suiteTitle"`
	Profile       string         `json:"profile"`
	BackendID     string         `json:"backendId"`
	Backend       string         `json:"backend"`
	Trigger       string         `json:"trigger"`
	Status        string         `json:"status"`
	Duration      string         `json:"duration"`
	StartedAt     time.Time      `json:"startedAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
	TotalSteps    int            `json:"totalSteps"`
	RunningSteps  int            `json:"runningSteps"`
	HealthySteps  int            `json:"healthySteps"`
	FailedSteps   int            `json:"failedSteps"`
	SkippedSteps  int            `json:"skippedSteps,omitempty"`
	PendingSteps  int            `json:"pendingSteps"`
	ProgressRatio float64        `json:"progressRatio"`
	Steps         []StepSnapshot `json:"steps"`
}

type Observer interface {
	SyncExecution(snapshot Snapshot)
}

type Service struct {
	// boots tracks bootExecution goroutines, so Close can wait for a boot that
	// is still setting up a backend before releasing it.
	boots sync.WaitGroup

	ctx    context.Context
	cancel context.CancelFunc
	queue  *queue.Memory

	suiteSource    suiteSource
	platformSource platformSource
	mockResetter   mockResetter
	registry       *agent.Registry
	coordinator    *agent.Coordinator
	agentSecret    string
	runtimeStore   RuntimeStore
	runtimeCache   executionCache
	runtimeTTL     time.Duration
	observers      []Observer
	logs           *logstream.Hub
	signals        *telemetrySet

	// instanceID names this control plane process, so an execution can say which
	// one runs it.
	instanceID string

	mu         sync.Mutex
	suiteMeta  map[string]suiteRuntimeMeta
	executions map[string]*executionState
	subs       map[string]map[chan StreamEvent]struct{}
	order      []string

	// saved is what each execution looked like when it was last written to the
	// store, so an unchanged one is not written again. Guarded by mu.
	saved map[string]saveMark

	// saveMu is held from reading an execution to writing it, so writes land in
	// the order their snapshots were taken. Taken before mu, never under it.
	saveMu sync.Mutex

	persistMu      sync.Mutex
	persistPending bool
	persistTimer   *time.Timer

	concurrencySem chan struct{}
}

const (
	maxStoredExecutions     = 200
	maxConcurrentExecutions = 10
)

type suiteSource interface {
	List() []suites.Definition
	Get(id string) (*suites.Definition, error)
	Resolve(ref string) (*suites.Definition, error)
	ResolveModuleFiles(name string) (map[string]string, error)
}

type platformSource interface {
	Load() (*platform.PlatformSettings, error)
}

// mockResetter is the mock engine as the execution service uses it: it tells
// the engine which runs exist and where their requests arrive, so stateful mocks
// keep one state per run, and it clears or drops that state.
type mockResetter interface {
	ResetSuiteState(ctx context.Context, suiteID string) error
	ResetExecutionState(ctx context.Context, executionID, suiteID string) error
	RegisterExecution(executionID, suiteID string)
	RegisterIngress(executionID, address string)
	DropExecutionState(executionID string)
}

type suiteRuntimeMeta struct {
	Author         string
	Branch         string
	Message        string
	FailureTarget  string
	DefaultTrigger string
}

type topologyNode = suites.TopologyNode

type topologyDuplicateNodeError struct {
	Node string
}

func (e *topologyDuplicateNodeError) Error() string {
	return "invalid suite topology: duplicate step " + `"` + e.Node + `"`
}

func (e *topologyDuplicateNodeError) Is(target error) bool {
	return target == ErrInvalidTopology
}

type topologyMissingDependencyError struct {
	Node       string
	Dependency string
}

func (e *topologyMissingDependencyError) Error() string {
	return "invalid suite topology: " + `"` + e.Node + `"` + " depends on missing step " + `"` + e.Dependency + `"`
}

func (e *topologyMissingDependencyError) Is(target error) bool {
	return target == ErrInvalidTopology
}

type topologyCycleError struct {
	Path []string
}

func (e *topologyCycleError) Error() string {
	return "invalid suite topology: dependency cycle detected: " + strings.Join(e.Path, " -> ")
}

func (e *topologyCycleError) Is(target error) bool {
	return target == ErrInvalidTopology
}

type executionState struct {
	record      ExecutionRecord
	workspaceID string
	runtime     executionRuntimeOverlay
	// masker hides the run's secrets in everything it records.
	masker      *secretMasker
	total       int
	completed   int
	stepStatus  map[string]string
	terminalErr error
	monitor     *liveSpan
	// networks records which Docker networks each step joins, and under which
	// aliases, so a service name claimed by more than one composed suite stays
	// unambiguous. Written once at boot, read by every step after that.
	networks networkPlan
	// backend is the instance the execution's steps run on, kept so the
	// execution's resources can be released on that same backend at the end.
	backend runner.Backend
	// suite is the resolved suite the run was started from.
	suite *suites.Definition
	// released is set once the backend has been told to tear the execution
	// down, so a finish and a shutdown never release it twice.
	released bool
}

type executionRuntimeOverlay struct {
	Env       map[string]string
	Services  map[string]serviceSpec
	// ServiceNames is every name the profile puts under services:, including
	// one with no setting this runtime reads, so each can be checked.
	ServiceNames []string
	SecretEnv    map[string]string
	// Secrets are the values to hide in what the run records.
	Secrets []string
}
