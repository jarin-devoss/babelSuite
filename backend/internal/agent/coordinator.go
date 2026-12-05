package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric"

	"github.com/babelsuite/babelsuite/internal/logstream"
)

var (
	ErrAssignmentNotFound = errors.New("assignment not found")
	ErrAssignmentClaimed  = errors.New("assignment already claimed")
	ErrAssignmentClosed   = errors.New("assignment already completed")
	// ErrLeaseExpired is a claimed step whose agent stopped renewing its
	// lease. It wraps context.DeadlineExceeded, which it used to be reported
	// as, leaving "context deadline exceeded" as the only clue that the
	// agent, not the step, had gone quiet.
	ErrLeaseExpired = fmt.Errorf("the agent stopped renewing the step's lease: %w", context.DeadlineExceeded)
	// ErrArtifactNotDeclared is a reported export the step never declared.
	ErrArtifactNotDeclared = errors.New("the step did not declare this export")
	// ErrArtifactTooLarge is one file over maxArtifactFileBytes.
	ErrArtifactTooLarge = fmt.Errorf("a file is over the %d byte limit", maxArtifactFileBytes)
	// ErrArtifactBudgetExceeded is a step's exports together over
	// maxStepArtifactBytes — checked again here because the agent's host runs
	// an untrusted step, the same as the local backend's own budget.
	ErrArtifactBudgetExceeded = fmt.Errorf("the step's exports together are over the %d byte limit", maxStepArtifactBytes)
)

type AssignmentObserver interface {
	AssignmentState(request StepRequest, state string, message string)
	AssignmentLog(request StepRequest, line logstream.Line)
}

type Coordinator struct {
	registry RegistryReader
	observer AssignmentObserver
	store    AssignmentStore
	hub      runtimeCache
	ttl      time.Duration
	// mocks gives out the mock gateway of a running execution.
	mocks    MockGatewaySource
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	mu             sync.Mutex
	assignments    map[string]*assignmentEntry
	persistMu      sync.Mutex
	persistPending bool
}

type runtimeCache interface {
	Enabled() bool
	ReadJSON(ctx context.Context, key string, target any) (bool, error)
	WriteJSON(ctx context.Context, key string, value any, ttl time.Duration) error
}

type RegistryReader interface {
	IsAvailable(agentID string) bool
	ListRegistrations() []Registration
}

type assignmentEntry struct {
	request         StepRequest
	status          AssignmentStatus
	claimedBy       string
	cancelRequested bool
	leaseDeadline   time.Time
	err             error
	done            chan struct{}
	completed       bool
	// artifacts holds the latest report for each export the agent has sent,
	// keyed by export path so a retried report replaces rather than doubles
	// what counts against artifactBytes.
	artifacts     map[string]ArtifactResult
	artifactBytes int64
}

func NewCoordinator(registry RegistryReader, observer AssignmentObserver) *Coordinator {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Coordinator{
		registry:    registry,
		observer:    observer,
		assignments: make(map[string]*assignmentEntry),
		cancel:      cancel,
	}
	c.wg.Add(1)
	go c.expiryLoop(ctx)
	registerCoordinatorGauge(c)
	return c
}

func (c *Coordinator) Close() {
	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()
}

func (c *Coordinator) Submit(request StepRequest) (StepRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	request.JobID = firstNonEmptyValue(strings.TrimSpace(request.JobID), request.ExecutionID+":"+request.Node.ID, uuid.NewString())
	if request.LeaseTTL <= 0 {
		request.LeaseTTL = 8 * time.Second
	}
	if _, exists := c.assignments[request.JobID]; exists {
		return StepRequest{}, fmt.Errorf("job %q already exists", request.JobID)
	}

	entry := &assignmentEntry{
		request: request,
		status:  AssignmentPending,
		done:    make(chan struct{}),
	}
	c.assignments[request.JobID] = entry
	c.schedulePersist()
	return request, nil
}

func (c *Coordinator) Wait(ctx context.Context, jobID string) error {
	entry, ok := c.lookup(jobID)
	if !ok {
		return ErrAssignmentNotFound
	}

	select {
	case <-ctx.Done():
		c.Cancel(jobID)
		return ctx.Err()
	case <-entry.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		current := c.assignments[jobID]
		if current == nil {
			return nil
		}
		return current.err
	}
}

func (c *Coordinator) Cleanup(jobID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.assignments, jobID)
	c.schedulePersist()
}

func (c *Coordinator) Claim(agentID string) (*StepRequest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now().UTC()
	for _, entry := range c.assignments {
		if entry.status != AssignmentPending {
			continue
		}
		if strings.TrimSpace(entry.request.BackendID) != strings.TrimSpace(agentID) {
			continue
		}
		entry.status = AssignmentRunning
		entry.claimedBy = agentID
		entry.leaseDeadline = now.Add(entry.request.LeaseTTL)
		requestCopy := entry.request
		c.schedulePersist()
		return &requestCopy, true
	}
	return nil, false
}

func (c *Coordinator) Extend(jobID, agentID string) (LeaseResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.assignments[jobID]
	if !ok {
		return LeaseResponse{}, ErrAssignmentNotFound
	}
	if entry.status != AssignmentRunning {
		return LeaseResponse{Status: entry.status, CancelRequested: entry.cancelRequested}, nil
	}
	if entry.claimedBy != agentID {
		return LeaseResponse{}, ErrAssignmentClaimed
	}

	entry.leaseDeadline = time.Now().UTC().Add(entry.request.LeaseTTL)
	c.schedulePersist()
	return LeaseResponse{
		Status:          entry.status,
		CancelRequested: entry.cancelRequested,
	}, nil
}

func (c *Coordinator) ReportState(jobID string, report StateReport) error {
	request, err := c.assignmentRequest(jobID, report.AgentID)
	if err != nil {
		return err
	}
	if c.observer != nil {
		c.observer.AssignmentState(request, report.State, report.Message)
	}
	return nil
}

func (c *Coordinator) ReportLog(jobID string, report LogReport) error {
	request, err := c.assignmentRequest(jobID, report.AgentID)
	if err != nil {
		return err
	}
	if c.observer != nil {
		c.observer.AssignmentLog(request, report.Line)
	}
	return nil
}

// ReportArtifact records an agent's report of one of its step's declared
// exports, before the step completes. A retried report for the same export
// replaces the one before it rather than counting twice against the step's
// byte budget.
func (c *Coordinator) ReportArtifact(jobID, agentID string, result ArtifactResult) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.assignments[jobID]
	if !ok {
		return ErrAssignmentNotFound
	}
	if entry.claimedBy != agentID {
		return ErrAssignmentClaimed
	}
	if entry.completed {
		return ErrAssignmentClosed
	}

	declared := false
	for _, export := range entry.request.ArtifactExports {
		if export.Path == result.Export {
			declared = true
			break
		}
	}
	if !declared {
		return ErrArtifactNotDeclared
	}

	var size int64
	for _, file := range result.Files {
		if int64(len(file.Content)) > maxArtifactFileBytes {
			return ErrArtifactTooLarge
		}
		size += int64(len(file.Content))
	}
	if entry.artifacts == nil {
		entry.artifacts = make(map[string]ArtifactResult)
	}
	previous := entry.artifactBytes
	if existing, found := entry.artifacts[result.Export]; found {
		for _, file := range existing.Files {
			previous -= int64(len(file.Content))
		}
	}
	if previous+size > maxStepArtifactBytes {
		return ErrArtifactBudgetExceeded
	}

	entry.artifactBytes = previous + size
	entry.artifacts[result.Export] = result
	return nil
}

// Artifacts returns what the job's agent has reported so far, one per export
// it has sent. An export the agent never reported is simply absent — the
// caller decides what that means once the job is done.
func (c *Coordinator) Artifacts(jobID string) []ArtifactResult {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.assignments[jobID]
	if !ok || len(entry.artifacts) == 0 {
		return nil
	}
	results := make([]ArtifactResult, 0, len(entry.artifacts))
	for _, result := range entry.artifacts {
		results = append(results, result)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Export < results[j].Export })
	return results
}

// AgentOwnsExecution reports whether agentID currently holds the claim on at
// least one of executionID's steps, not yet completed. The mock relay checks
// this so a request reaches only the execution its own agent is running,
// never another agent's or another run's.
func (c *Coordinator) AgentOwnsExecution(agentID, executionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.assignments {
		if entry.completed {
			continue
		}
		if entry.claimedBy == agentID && entry.request.ExecutionID == executionID {
			return true
		}
	}
	return false
}

func (c *Coordinator) Complete(jobID string, request CompleteRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.assignments[jobID]
	if !ok {
		return ErrAssignmentNotFound
	}
	if entry.claimedBy != request.AgentID {
		return ErrAssignmentClaimed
	}
	if entry.completed {
		return nil
	}

	entry.completed = true
	entry.leaseDeadline = time.Time{}
	switch {
	case entry.cancelRequested:
		entry.status = AssignmentCanceled
		entry.err = context.Canceled
	case strings.TrimSpace(request.Error) != "":
		entry.status = AssignmentFailed
		entry.err = errors.New(request.Error)
	default:
		entry.status = AssignmentSucceeded
		entry.err = nil
	}
	close(entry.done)
	c.schedulePersist()
	return nil
}

func (c *Coordinator) Cancel(jobID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.assignments[jobID]
	if !ok || entry.completed {
		return false
	}

	if entry.status == AssignmentPending {
		entry.completed = true
		entry.status = AssignmentCanceled
		entry.err = context.Canceled
		close(entry.done)
		c.schedulePersist()
		return true
	}

	entry.cancelRequested = true
	c.schedulePersist()
	return true
}

func (c *Coordinator) lookup(jobID string) (*assignmentEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.assignments[jobID]
	return entry, ok
}

func (c *Coordinator) assignmentRequest(jobID, agentID string) (StepRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.assignments[jobID]
	if !ok {
		return StepRequest{}, ErrAssignmentNotFound
	}
	if entry.claimedBy != agentID {
		return StepRequest{}, ErrAssignmentClaimed
	}
	if entry.completed {
		return StepRequest{}, ErrAssignmentClosed
	}
	return entry.request, nil
}

func (c *Coordinator) expiryLoop(ctx context.Context) {
	defer c.wg.Done()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.mu.Lock()
			now := time.Now().UTC()
			for _, entry := range c.assignments {
				if entry.completed || entry.status != AssignmentRunning {
					continue
				}
				if entry.leaseDeadline.IsZero() || now.Before(entry.leaseDeadline) {
					continue
				}
				entry.completed = true
				entry.status = AssignmentFailed
				entry.err = fmt.Errorf("%w (agent %s, silent for over %s)", ErrLeaseExpired, entry.claimedBy, entry.request.LeaseTTL)
				close(entry.done)
				agentMetrics.leaseExpiries.Add(ctx, 1, metric.WithAttributes(jobAttributes(entry.request)...))
			}
			c.mu.Unlock()
			c.persistAssignments()
		}
	}
}

func (c *Coordinator) statusTallies() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	counts := make(map[string]int64)
	for _, entry := range c.assignments {
		counts[string(entry.status)]++
	}
	return counts
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
