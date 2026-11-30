package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/strutil"
)

type BrokerDispatcher struct {
	backendID   string
	registry    RegistryReader
	coordinator *Coordinator
}

func NewBrokerDispatcher(backendID string, registry RegistryReader, coordinator *Coordinator) *BrokerDispatcher {
	return &BrokerDispatcher{
		backendID:   backendID,
		registry:    registry,
		coordinator: coordinator,
	}
}

// backendAgentSatisfiesDevices checks the one agent this backend is served
// by, not any agent the registry happens to have: a backend is served by one
// agent (see agentCapacity in internal/execution/backend.go), and a device
// another backend's agent has is not reachable from this run.
func backendAgentSatisfiesDevices(registrations []Registration, backendID string, devices []string) bool {
	for _, reg := range registrations {
		if strings.TrimSpace(reg.AgentID) != backendID {
			continue
		}
		return agentHasDevices(reg.Capabilities, devices)
	}
	return false
}

func (d *BrokerDispatcher) IsAvailable(context.Context) bool {
	if d == nil || d.registry == nil {
		return false
	}
	if registry, ok := d.registry.(*Registry); ok && registry == nil {
		return false
	}
	return d.registry.IsAvailable(d.backendID)
}

// Release queues the end-of-execution job for this backend's agent, without
// waiting for it: the execution is already over, and a cleanup that cannot
// run must not hold its completion up. The job is dropped from the
// coordinator once done, or after two minutes if no agent claims it.
func (d *BrokerDispatcher) Release(executionID string) {
	if d == nil || d.coordinator == nil {
		return
	}
	assignment, err := d.coordinator.Submit(StepRequest{
		JobID:       executionID + ":" + ReleaseKind,
		ExecutionID: executionID,
		BackendID:   d.backendID,
		LeaseTTL:    30 * time.Second,
		Node:        StepNode{ID: ReleaseKind, Name: ReleaseKind, Kind: ReleaseKind},
	})
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = d.coordinator.Wait(ctx, assignment.JobID)
		d.coordinator.Cleanup(assignment.JobID)
	}()
}

func (d *BrokerDispatcher) Dispatch(ctx context.Context, request StepRequest, _ func(logstream.Line), onArtifact func(ArtifactResult)) error {
	if d == nil || d.coordinator == nil {
		return errors.New("remote broker is not configured")
	}

	if len(request.Node.Devices) > 0 && d.registry != nil {
		if !backendAgentSatisfiesDevices(d.registry.ListRegistrations(), d.backendID, request.Node.Devices) {
			return errors.New("this backend's agent does not declare device requirements (" +
				strings.Join(request.Node.Devices, ", ") + "); set AGENT_DEVICES on it")
		}
	}

	request.BackendID = strutil.FirstNonEmpty(request.BackendID, d.backendID)
	assignment, err := d.coordinator.Submit(request)
	if err != nil {
		return err
	}
	defer d.coordinator.Cleanup(assignment.JobID)

	waitErr := d.coordinator.Wait(ctx, assignment.JobID)
	// Fetched before Cleanup (deferred above) removes the assignment, and
	// handed on whether the step passed or failed: an enforced export is
	// collected "on=always" too, and a failed step's report is the evidence
	// of why.
	if onArtifact != nil {
		for _, result := range d.coordinator.Artifacts(assignment.JobID) {
			onArtifact(result)
		}
	}
	return waitErr
}
