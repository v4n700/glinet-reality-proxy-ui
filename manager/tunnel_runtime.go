package main

import (
	"context"
	"errors"
	"sync"
)

var (
	errTunnelRuntimeUnavailable  = errors.New("tunnel-runtime-unavailable")
	errTunnelStartFailed         = errors.New("tunnel-start-failed")
	errTunnelInterrupted         = errors.New("tunnel-interrupted")
	errTunnelCleanupFailed       = errors.New("tunnel-cleanup-failed")
	errStockVPNActive            = errors.New("stock-vpn-active")
	errStockVPNUnknown           = errors.New("stock-vpn-unknown")
	errTunnelNetworkUnsupported  = errors.New("tunnel-network-unsupported")
	errTunnelWatchdogFailed      = errors.New("tunnel-watchdog-failed")
	errTunnelDNSRelayFailed      = errors.New("tunnel-dns-relay-failed")
	errTunnelClassifierFailed    = errors.New("tunnel-dns-classifier-failed")
	errTunnelPolicyPrepareFailed = errors.New("tunnel-policy-prepare-failed")
	errTunnelPolicyApplyFailed   = errors.New("tunnel-policy-apply-failed")
)

type tunnelRunState struct {
	State        string `json:"state"`
	Revision     uint32 `json:"revision,omitempty"`
	Priority     int    `json:"priority,omitempty"`
	Error        string `json:"error,omitempty"`
	TrialSeconds int    `json:"trialSeconds,omitempty"`
}

// The driver reports readiness only after its data-plane check. It owns
// cleanup and returns only once the attempt has finished.
type tunnelDriver func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) error

type tunnelRuntime struct {
	ctx          context.Context
	driver       tunnelDriver
	mu           sync.Mutex
	state        tunnelRunState
	cancel       context.CancelFunc
	done         chan struct{}
	trialSeconds int
}

func newTunnelRuntime(ctx context.Context, driver tunnelDriver) *tunnelRuntime {
	return &tunnelRuntime{ctx: ctx, driver: driver, state: tunnelRunState{State: "stopped"}}
}

func (r *tunnelRuntime) status() *tunnelRunState {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.state
	state.TrialSeconds = r.trialSeconds
	return &state
}

func (r *tunnelRuntime) start(s store, revision uint32) error {
	if r == nil {
		return errTunnelRuntimeUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil {
		return errTunnelRuntimeUnavailable
	}
	if r.state.Error == errTunnelCleanupFailed.Error() {
		return errTunnelCleanupFailed
	}
	if r.done != nil {
		if r.state.Revision == revision && (r.state.State == "connecting" || r.state.State == "connected") {
			return nil
		}
		return errBusy
	}
	plan, err := s.loadTunnelPlan()
	if err != nil {
		return err
	}
	if plan.Revision == 0 {
		return errTunnelNotConfigured
	}
	if revision != plan.Revision {
		return errTunnelConflict
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.state = tunnelRunState{State: "connecting", Revision: plan.Revision}
	r.cancel = cancel
	r.done = make(chan struct{})
	go r.run(ctx, s, plan)
	return nil
}

func (r *tunnelRuntime) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done == nil {
		if r.state.Error == errTunnelCleanupFailed.Error() {
			return
		}
		r.state = tunnelRunState{State: "stopped"}
		return
	}
	r.state.State = "stopping"
	r.cancel()
}

func (r *tunnelRuntime) close() {
	r.stop()
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (r *tunnelRuntime) run(ctx context.Context, s store, plan tunnelPlan) {
	var failure error
	finished := false
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.cancel()
		if errors.Is(failure, errTunnelCleanupFailed) {
			r.state.State, r.state.Error = "error", errTunnelCleanupFailed.Error()
		} else if finished || r.state.State == "stopping" || r.ctx.Err() != nil {
			r.state = tunnelRunState{State: "stopped"}
		} else {
			r.state.State = "error"
			r.state.Error = publicError(failure)
		}
		close(r.done)
		r.cancel, r.done = nil, nil
	}()

	failure = errTunnelProfile
	policy := compileTunnelPolicy(plan)
	for index, candidate := range s.resolveTunnelProfiles(plan.Profiles) {
		if ctx.Err() != nil {
			return
		}
		if candidate.err != nil {
			continue
		}
		ready := false
		err := r.driver(ctx, policy, candidate.profile, func(state string) {
			if state == "connected" {
				ready = true
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.state.State == "stopping" || ctx.Err() != nil {
				return
			}
			r.state.State, r.state.Priority = state, index+1
			if state == "blocked" {
				r.state.Error = errTunnelInterrupted.Error()
			}
		})
		switch {
		case errors.Is(err, errTunnelCleanupFailed):
			failure = err
			return
		case ctx.Err() != nil:
			return
		case errors.Is(err, errStockVPNActive), errors.Is(err, errStockVPNUnknown), errors.Is(err, errTunnelNetworkUnsupported):
			failure = err
			return
		case ready && err == nil:
			finished = true
			return
		case ready:
			failure = errTunnelInterrupted
			return
		case errors.Is(err, errXrayUnavailable), errors.Is(err, errSocksUnavailable),
			errors.Is(err, errTunnelWatchdogFailed), errors.Is(err, errTunnelClassifierFailed),
			errors.Is(err, errTunnelPolicyPrepareFailed), errors.Is(err, errTunnelPolicyApplyFailed):
			failure = err
			return
		case errors.Is(err, errTunnelDNSRelayFailed):
			failure = err
		case errors.Is(err, errXrayConfig):
			if !errors.Is(failure, errTunnelDNSRelayFailed) {
				failure = err
			}
		default:
			if failure == errTunnelProfile {
				failure = errTunnelStartFailed
			}
		}
	}
}
