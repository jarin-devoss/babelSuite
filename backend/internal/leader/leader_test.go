package leader

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// memoryLeases is one lease without a clock: it is free until taken.
type memoryLeases struct {
	mu    sync.Mutex
	owner string
	err   error
}

func (m *memoryLeases) AcquireLease(_ context.Context, _, owner string, _ time.Duration) (bool, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, "", m.err
	}
	if m.owner == "" || m.owner == owner {
		m.owner = owner
		return true, owner, nil
	}
	return false, m.owner, nil
}

func (m *memoryLeases) ReleaseLease(_ context.Context, _, owner string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.owner == owner {
		m.owner = ""
	}
	return nil
}

func (m *memoryLeases) set(owner string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.owner, m.err = owner, err
}

func fast(leases Leases, owner string) *Election {
	return &Election{Leases: leases, Owner: owner, TTL: 80 * time.Millisecond, Every: 10 * time.Millisecond}
}

func TestAStandbyTakesOverWhenTheLeaderReleases(t *testing.T) {
	leases := &memoryLeases{}
	first, second := fast(leases, "first"), fast(leases, "second")
	if err := first.Acquire(context.Background(), func(string) { t.Error("the first had to wait") }); err != nil {
		t.Fatal(err)
	}

	waiting := make(chan string, 1)
	took := make(chan error, 1)
	go func() { took <- second.Acquire(context.Background(), func(holder string) { waiting <- holder }) }()
	if holder := <-waiting; holder != "first" {
		t.Fatalf("waiting for %q", holder)
	}
	select {
	case <-took:
		t.Fatal("the standby ran beside the leader")
	case <-time.After(50 * time.Millisecond):
	}

	if err := first.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-took:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the standby did not take over")
	}
}

func TestKeepStopsWhenAnotherHoldsTheLease(t *testing.T) {
	leases := &memoryLeases{owner: "first"}
	done := make(chan error, 1)
	go func() { done <- fast(leases, "first").Keep(context.Background()) }()
	time.Sleep(40 * time.Millisecond)
	leases.set("second", nil)
	select {
	case err := <-done:
		if !errors.Is(err, ErrLost) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kept running without the lease")
	}
}

// A short outage of the store is ridden out; one as long as the lease is not,
// because another control plane may then take it.
func TestKeepRidesOutAShortOutageOnly(t *testing.T) {
	leases := &memoryLeases{owner: "first"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	election := &Election{Leases: leases, Owner: "first", TTL: 300 * time.Millisecond, Every: 10 * time.Millisecond}
	go func() { done <- election.Keep(ctx) }()

	leases.set("first", errors.New("unreachable"))
	time.Sleep(60 * time.Millisecond)
	leases.set("first", nil)
	select {
	case err := <-done:
		t.Fatalf("gave up on a short outage: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	leases.set("first", errors.New("unreachable"))
	select {
	case err := <-done:
		if !errors.Is(err, ErrLost) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("kept running through an outage longer than the lease")
	}
}
