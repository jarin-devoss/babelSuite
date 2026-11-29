package agent

import (
	"context"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/strutil"
)

type Service struct {
	info     Info
	executor Executor

	mu   sync.Mutex
	jobs map[string]context.CancelFunc

	// What the agent's host holds per execution, and how to remove one, for
	// the control plane's Environments page. Set by the agent binary, which
	// owns the Docker those executions run on.
	inventory func(ctx context.Context) (any, error)
	reap      func(ctx context.Context, executionID string) error
}

// ConfigureInventory serves list on the agent's inventory endpoint and reap
// on its per-execution reap endpoint.
func (s *Service) ConfigureInventory(list func(ctx context.Context) (any, error), reap func(ctx context.Context, executionID string) error) {
	s.inventory, s.reap = list, reap
}

func NewService(info Info, executor Executor) *Service {
	return &Service{
		info: Info{
			AgentID:      strutil.FirstNonEmpty(info.AgentID, "agent-"+uuid.NewString()[:8]),
			Name:         strutil.FirstNonEmpty(info.Name, "babelsuite-agent"),
			HostURL:      info.HostURL,
			Status:       strutil.FirstNonEmpty(info.Status, "ready"),
			Capabilities: append([]string{}, info.Capabilities...),
		},
		executor: executor,
		jobs:     make(map[string]context.CancelFunc),
	}
}

func (s *Service) Info() Info {
	if s == nil {
		return Info{}
	}
	return s.info
}

func (s *Service) Stream(ctx context.Context, request StepRequest, emit func(StreamMessage)) {
	if s == nil || s.executor == nil {
		emit(StreamMessage{Type: "done", JobID: request.JobID, Error: "agent executor is not configured"})
		return
	}

	attrs := jobAttributes(request)
	spanCtx, span := agentMetrics.tracer.Start(ctx, "agent.stream",
		trace.WithAttributes(attrs...),
	)
	defer span.End()

	request.JobID = strutil.FirstNonEmpty(request.JobID, request.ExecutionID+":"+request.Node.ID, uuid.NewString())
	jobCtx, cancel := context.WithCancel(spanCtx)
	s.registerJob(request.JobID, cancel)
	defer s.unregisterJob(request.JobID)

	emit(StreamMessage{Type: "state", JobID: request.JobID})
	err := s.executor.Run(jobCtx, request, func(line logstream.Line) {
		lineCopy := line
		emit(StreamMessage{Type: "log", JobID: request.JobID, Line: &lineCopy})
	})
	if err != nil {
		// Not the message: it may hold a secret, and this agent does not know which.
		span.SetStatus(codes.Error, "step failed")
		emit(StreamMessage{Type: "done", JobID: request.JobID, Error: err.Error()})
		return
	}

	emit(StreamMessage{Type: "done", JobID: request.JobID})
}

func (s *Service) Cancel(jobID string) bool {
	s.mu.Lock()
	cancel := s.jobs[jobID]
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (s *Service) Cleanup(jobID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.jobs[jobID]; !ok {
		return false
	}
	delete(s.jobs, jobID)
	return true
}

func (s *Service) registerJob(jobID string, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs[jobID] = cancel
}

func (s *Service) unregisterJob(jobID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, jobID)
}

