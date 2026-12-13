package execution

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/babelsuite/babelsuite/internal/suites"
)

// recordingStore keeps every batch it was asked to save.
type recordingStore struct {
	mu     sync.Mutex
	loaded []PersistedExecution
	saves  [][]PersistedExecution
}

func (s *recordingStore) LoadExecutionRuntime(context.Context) ([]PersistedExecution, error) {
	return append([]PersistedExecution{}, s.loaded...), nil
}

func (s *recordingStore) SaveExecutionRuntime(_ context.Context, executions []PersistedExecution) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, append([]PersistedExecution{}, executions...))
	return nil
}

func (s *recordingStore) savedIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for _, batch := range s.saves {
		for _, item := range batch {
			ids = append(ids, item.Record.ID)
		}
	}
	return ids
}

// A launch that has been answered is in the store: a control plane killed right
// after it must still find the run when it comes back.
func TestALaunchIsStoredBeforeItIsAnswered(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), nil)
	t.Cleanup(service.Close)
	store := &recordingStore{}
	service.ConfigureRuntimeStore(store)

	summary, err := service.CreateExecution(context.Background(), CreateRequest{
		SuiteID:     "payment-suite",
		Profile:     "local.yaml",
		WorkspaceID: "workspace-1",
	})
	if err != nil {
		t.Fatalf("create execution: %v", err)
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.saves) == 0 {
		t.Fatal("nothing was saved by the time the launch was answered")
	}
	first := store.saves[0]
	if len(first) != 1 || first[0].Record.ID != summary.ID || first[0].Record.WorkspaceID != "workspace-1" {
		t.Fatalf("first save: %+v, want just %s in workspace-1", first, summary.ID)
	}
}

// Runs loaded at start-up are in the store already. Writing them all again put
// every old run ahead of the first new one.
func TestRestoredRunsAreNotWrittenAgain(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), nil)
	t.Cleanup(service.Close)
	started := time.Now().Add(-time.Hour).UTC()
	store := &recordingStore{loaded: []PersistedExecution{
		{Record: ExecutionRecord{ID: "run-old-1", Status: "Healthy", StartedAt: started, UpdatedAt: started}},
		{Record: ExecutionRecord{ID: "run-old-2", Status: "Failed", StartedAt: started, UpdatedAt: started}},
	}}
	service.ConfigureRuntimeStore(store)

	service.persistExecutionStore()

	if ids := store.savedIDs(); len(ids) != 0 {
		t.Fatalf("saved %v again, want nothing", ids)
	}
}

// statusStore keeps the status each run was last written with. A write can be
// held, to stand for a database that is slow to take it.
type statusStore struct {
	mu      sync.Mutex
	status  map[string]string
	hold    chan struct{} // when set, the next write waits for it
	holding chan struct{} // closed once that write is waiting
	onSave  func(status string)
}

func (s *statusStore) LoadExecutionRuntime(context.Context) ([]PersistedExecution, error) {
	return nil, nil
}

func (s *statusStore) SaveExecutionRuntime(_ context.Context, executions []PersistedExecution) error {
	s.mu.Lock()
	hold := s.hold
	s.hold = nil
	s.mu.Unlock()
	if hold != nil {
		close(s.holding)
		<-hold
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == nil {
		s.status = map[string]string{}
	}
	for _, item := range executions {
		s.status[item.Record.ID] = item.Record.Status
		if s.onSave != nil {
			s.onSave(item.Record.Status)
		}
	}
	return nil
}

func (s *statusStore) stored(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status[id]
}

// oneStepRun puts a run with a single unfinished step into the service.
func oneStepRun(t *testing.T, service *Service, id string) {
	t.Helper()
	service.mu.Lock()
	defer service.mu.Unlock()
	service.executions[id] = &executionState{
		record: ExecutionRecord{
			ID:        id,
			Status:    "Booting",
			StartedAt: time.Now().UTC(),
			Suite:     ExecutionSuite{ID: "payment-suite"},
		},
		total: 1,
	}
	service.order = append(service.order, id)
	service.logs.Open(id)
}

// A control plane killed right after a run finished came back to it as running,
// and ended it as interrupted: the finish waited for the next batch of writes.
// It is in the store before anyone is told of it.
func TestAFinishedRunIsStoredBeforeItIsAnnounced(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(service *Service, id string)
		want string
	}{
		{"healthy", func(s *Service, id string) { s.markNodeHealthy(id, "smoke", "passed") }, "Healthy"},
		{"failed", func(s *Service, id string) { s.markNodeFailed(id, "smoke", "broke", true) }, "Failed"},
		{"boot failure", func(s *Service, id string) { s.failBootedExecution(id, errors.New("no network")) }, "Failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := NewService(suites.NewWorkspaceService(), nil)
			t.Cleanup(service.Close)
			store := &statusStore{}
			service.ConfigureRuntimeStore(store)
			oneStepRun(t, service, "run-1")

			tc.end(service, "run-1")

			if got := store.stored("run-1"); got != tc.want {
				t.Fatalf("stored as %q when the finish returned, want %q", got, tc.want)
			}
		})
	}

	t.Run("before the page hears of it", func(t *testing.T) {
		service := NewService(suites.NewWorkspaceService(), nil)
		t.Cleanup(service.Close)
		events := make(chan StreamEvent, 8)
		toldFirst := false
		store := &statusStore{onSave: func(status string) {
			if status == "Healthy" && len(events) > 0 {
				toldFirst = true
			}
		}}
		service.ConfigureRuntimeStore(store)
		oneStepRun(t, service, "run-1")
		service.mu.Lock()
		service.subs["run-1"] = map[chan StreamEvent]struct{}{events: {}}
		service.mu.Unlock()

		service.markNodeHealthy("run-1", "smoke", "passed")

		store.mu.Lock()
		defer store.mu.Unlock()
		if got := store.status["run-1"]; got != "Healthy" {
			t.Fatalf("stored as %q when the finish returned, want Healthy", got)
		}
		if toldFirst {
			t.Fatal("the page was told the run is Healthy before it was stored")
		}
		if len(events) != 1 {
			t.Fatalf("the page was sent %d events, want 1", len(events))
		}
	})
}

// A write that was already on its way when the run finished, and is slow to
// land, must not put the old status back over the final one.
func TestAnEarlierWriteCannotOverwriteTheFinish(t *testing.T) {
	service := NewService(suites.NewWorkspaceService(), nil)
	t.Cleanup(service.Close)
	release := make(chan struct{})
	store := &statusStore{hold: release, holding: make(chan struct{})}
	service.ConfigureRuntimeStore(store)
	oneStepRun(t, service, "run-1")

	earlier := make(chan struct{})
	go func() {
		defer close(earlier)
		service.persistExecutionStore()
	}()
	<-store.holding

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		service.markNodeHealthy("run-1", "smoke", "passed")
	}()
	// Long enough for the finish to be written, if nothing makes it wait.
	select {
	case <-finished:
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-earlier
	<-finished

	if got := store.stored("run-1"); got != "Healthy" {
		t.Fatalf("stored as %q after both writes landed, want Healthy", got)
	}
}

// firstHeard records the runs an observer was told of, in the order it first
// heard of each.
type firstHeard struct {
	mu     sync.Mutex
	ids    []string
	status map[string]string
}

func (o *firstHeard) SyncExecution(snapshot Snapshot) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.status == nil {
		o.status = map[string]string{}
	}
	if _, known := o.status[snapshot.ID]; !known {
		o.ids = append(o.ids, snapshot.ID)
	}
	o.status[snapshot.ID] = snapshot.Status
}

// The Runs page lists what the observers were told. They hear of a run when it
// changes, and loading one is not a change, so the page was empty after every
// restart. Oldest first, a run the restart interrupted included, because the
// page shows the last one heard of on top.
func TestRestoredRunsReachTheObservers(t *testing.T) {
	observer := &firstHeard{}
	service := NewService(suites.NewWorkspaceService(), observer)
	t.Cleanup(service.Close)
	older := time.Now().Add(-2 * time.Hour).UTC()
	newer := time.Now().Add(-time.Hour).UTC()
	service.ConfigureRuntimeStore(&recordingStore{loaded: []PersistedExecution{
		{Record: ExecutionRecord{ID: "run-cut-off", Status: "Booting", StartedAt: newer, UpdatedAt: newer}},
		{Record: ExecutionRecord{ID: "run-done", Status: "Healthy", StartedAt: older, UpdatedAt: older}},
	}})

	observer.mu.Lock()
	defer observer.mu.Unlock()
	if got := strings.Join(observer.ids, ","); got != "run-done,run-cut-off" {
		t.Fatalf("observers heard of %q, want run-done,run-cut-off", got)
	}
	if got := observer.status["run-cut-off"]; got != StatusInterrupted {
		t.Fatalf("the cut-off run was left as %q, want %q", got, StatusInterrupted)
	}
}
