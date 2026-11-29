// Package leader picks the one control plane that runs. An execution, its step
// queue and its live streams are in that process's memory, so a second control
// plane on the same store waits as a standby instead of running beside it.
package leader

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	// LeaseName is the lease the running control plane holds.
	LeaseName = "control-plane"
	// TTL is how long a control plane that stopped without releasing the lease
	// keeps its standby waiting.
	TTL = 15 * time.Second
	// RenewEvery fits several renewals in one TTL.
	RenewEvery = 3 * time.Second
)

// ErrLost means another control plane may be running, so this one must stop.
var ErrLost = errors.New("the control plane lease was lost")

// Leases is where leases are kept: the primary store.
type Leases interface {
	AcquireLease(ctx context.Context, name, owner string, ttl time.Duration) (bool, string, error)
	ReleaseLease(ctx context.Context, name, owner string) error
}

// Election is one control plane's part in picking the one that runs.
type Election struct {
	Leases Leases
	Owner  string
	TTL    time.Duration
	Every  time.Duration
}

// New is an election with the usual timing.
func New(leases Leases, owner string) *Election {
	return &Election{Leases: leases, Owner: owner, TTL: TTL, Every: RenewEvery}
}

// Acquire blocks until this control plane holds the lease, or ctx ends. waiting
// is told who holds it, each time that changes.
func (e *Election) Acquire(ctx context.Context, waiting func(holder string)) error {
	last := ""
	for {
		held, holder, err := e.Leases.AcquireLease(ctx, LeaseName, e.Owner, e.TTL)
		switch {
		case err != nil:
			slog.Warn("could not ask for the control plane lease", "error", err)
		case held:
			return nil
		case holder != last:
			last = holder
			waiting(holder)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(e.Every):
		}
	}
}

// Keep renews the lease until ctx ends. It returns ErrLost when another holds
// it, or when it could not be renewed for so long that another soon may.
func (e *Election) Keep(ctx context.Context) error {
	ticker := time.NewTicker(e.Every)
	defer ticker.Stop()
	renewed := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		attempt, cancel := context.WithTimeout(ctx, e.Every)
		asked := time.Now()
		held, holder, err := e.Leases.AcquireLease(attempt, LeaseName, e.Owner, e.TTL)
		cancel()
		switch {
		case ctx.Err() != nil:
			return nil
		case err == nil && held:
			renewed = asked
		case err == nil:
			return fmt.Errorf("%w: %s holds it", ErrLost, holder)
		case time.Since(renewed) >= e.TTL-e.Every:
			return fmt.Errorf("%w: not renewed since %s: %w", ErrLost, renewed.Format(time.RFC3339), err)
		default:
			slog.Warn("could not renew the control plane lease", "error", err)
		}
	}
}

// Release lets a standby take over at once. Call it after everything this
// control plane ran has stopped.
func (e *Election) Release(ctx context.Context) error {
	return e.Leases.ReleaseLease(ctx, LeaseName, e.Owner)
}
