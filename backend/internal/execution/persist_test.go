package execution

import (
	"context"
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
