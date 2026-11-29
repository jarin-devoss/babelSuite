package agent

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/babelsuite/babelsuite/internal/logstream"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

type Worker struct {
	agentID      string
	pollInterval time.Duration
	controlPlane *ControlPlaneClient
	service      *Service
}

func NewWorker(agentID string, pollInterval time.Duration, controlPlane *ControlPlaneClient, service *Service) *Worker {
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	return &Worker{
		agentID:      agentID,
		pollInterval: pollInterval,
		controlPlane: controlPlane,
		service:      service,
	}
}

func (w *Worker) Run(ctx context.Context) error {
	if w == nil || w.controlPlane == nil || w.service == nil {
		return errors.New("worker is not configured")
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		claimCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		assignment, err := w.controlPlane.ClaimNext(claimCtx, w.agentID)
		cancel()
		if err != nil {
			select {
			case <-time.After(w.pollInterval):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if assignment == nil {
			select {
			case <-time.After(w.pollInterval):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		w.runAssignment(ctx, *assignment)
	}
}

func (w *Worker) runAssignment(ctx context.Context, request StepRequest) {
	spanCtx, span := agentMetrics.tracer.Start(ctx, "agent.run_assignment")
	attrs := jobAttributes(request)
	span.SetAttributes(attrs...)
	agentMetrics.jobsStarted.Add(ctx, 1, metric.WithAttributes(attrs...))

	defer func() {
		span.End()
	}()

	_ = w.controlPlane.ReportState(spanCtx, request.JobID, StateReport{
		AgentID: w.agentID,
		State:   "claimed",
	})
	_ = w.controlPlane.ReportState(spanCtx, request.JobID, StateReport{
		AgentID: w.agentID,
		State:   "running",
	})

	jobCtx, cancel := context.WithCancel(spanCtx)
	defer cancel()

	leaseDone := make(chan struct{})
	go w.extendLease(jobCtx, request, cancel, leaseDone)

	var runErr error
	w.service.Stream(jobCtx, request, func(message StreamMessage) {
		switch message.Type {
		case "log":
			if message.Line != nil {
				_ = w.controlPlane.ReportLog(jobCtx, request.JobID, w.agentID, *message.Line)
			}
		case "done":
			if message.Error != "" {
				runErr = errors.New(message.Error)
			}
		}
	})

	close(leaseDone)

	if errors.Is(runErr, context.Canceled) || errors.Is(jobCtx.Err(), context.Canceled) {
		_ = w.controlPlane.ReportState(spanCtx, request.JobID, StateReport{
			AgentID: w.agentID,
			State:   "canceled",
		})
	}

	completeErr := ""
	if runErr != nil {
		completeErr = runErr.Error()
		// Not the message: it may hold a secret, and this agent does not know which.
		span.SetStatus(codes.Error, "step failed")
	}
	if runErr == nil && jobCtx.Err() != nil {
		completeErr = jobCtx.Err().Error()
	}
	agentMetrics.jobsFinished.Add(ctx, 1, metric.WithAttributes(attrs...))
	if err := w.controlPlane.Complete(spanCtx, request.JobID, CompleteRequest{
		AgentID: w.agentID,
		Error:   completeErr,
	}); err != nil {
		slog.ErrorContext(spanCtx, "failed to complete job on control plane", "jobID", request.JobID, "error", err)
	}
}

func (w *Worker) extendLease(ctx context.Context, request StepRequest, cancel context.CancelFunc, done <-chan struct{}) {
	interval := request.LeaseTTL / 2
	if interval <= 0 {
		interval = 3 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// A failed renewal is retried rather than fatal: the step is given up
	// only once the lease has run out on the control plane too, which has
	// then failed the step already. One slow request over a NAT used to
	// cancel a step that was running fine.
	renewed := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			leaseCtx, leaseCancel := context.WithTimeout(context.Background(), 5*time.Second)
			response, err := w.controlPlane.ExtendLease(leaseCtx, request.JobID, w.agentID)
			leaseCancel()
			switch {
			case err == nil && response.CancelRequested:
				cancel()
				return
			case err == nil:
				renewed = time.Now()
			case time.Since(renewed) >= request.LeaseTTL:
				slog.Error("step lease lapsed; stopping the step", "jobID", request.JobID, "error", err)
				cancel()
				return
			default:
				slog.Warn("lease renewal failed; retrying", "jobID", request.JobID, "error", err)
			}
		}
	}
}

func (w *Worker) ForwardLog(ctx context.Context, jobID string, line logstream.Line) error {
	return w.controlPlane.ReportLog(ctx, jobID, w.agentID, line)
}
