package main

import (
	"context"
	"errors"
	"sync"
	"time"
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
	errTunnelIPv6Protection      = errors.New("tunnel-ipv6-protection-unsupported")
	errTunnelProtectionFailed    = errors.New("tunnel-protection-failed")
	errTunnelProtectionHeld      = errors.New("tunnel-protection-held")
)

type tunnelRunState struct {
	State          string            `json:"state"`
	Revision       uint32            `json:"revision,omitempty"`
	Priority       int               `json:"priority,omitempty"`
	Error          string            `json:"error,omitempty"`
	Active         *tunnelRunProfile `json:"activeProfile,omitempty"`
	KillSwitch     *bool             `json:"killSwitch,omitempty"`
	ProtectionHeld bool              `json:"protectionHeld,omitempty"`
}

type tunnelRunProfile struct {
	Subscription string `json:"subscription"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         uint16 `json:"port"`
}

type previewHealth struct {
	failure      error
	failedProbes int
}

func (h *previewHealth) observe(err error) error {
	var failure error
	if errors.Is(err, errTunnelClassifierFailed) {
		failure = errTunnelClassifierFailed
	} else if err != nil {
		failure = errTunnelInterrupted
	}
	if failure != h.failure {
		h.failure = failure
		h.failedProbes = 0
	}
	if failure != nil {
		h.failedProbes++
		if h.failedProbes >= 2 {
			return failure
		}
	}
	return nil
}

const (
	tunnelFailoverDelay    = time.Second
	tunnelMaxFailoverDelay = 8 * time.Second
	tunnelStablePeriod     = time.Minute
)

// The driver reports readiness only after its data-plane check. It owns
// cleanup and returns only once the attempt has finished.
type tunnelDriver func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) error

type tunnelProtection interface {
	arm(context.Context, *tunnelPolicy) (held bool, err error)
	release() error
}

type tunnelRuntime struct {
	ctx              context.Context
	driver           tunnelDriver
	mu               sync.Mutex
	state            tunnelRunState
	cancel           context.CancelFunc
	done             chan struct{}
	protection       tunnelProtection
	releaseRequested bool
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
	if state.State != "connected" {
		state.Active = nil
	}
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
	if r.state.ProtectionHeld {
		return errTunnelProtectionHeld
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
	killSwitch, err := s.loadKillSwitch()
	if err != nil {
		return err
	}
	var protectedPolicy *tunnelPolicy
	if killSwitch && r.protection != nil {
		setup, cancel := context.WithTimeout(r.ctx, 12*time.Second)
		defer cancel()
		policy, err := effectiveTunnelPolicy(setup, s, plan)
		held := false
		if err == nil {
			err = validateProtectedPolicy(policy)
		}
		if err == nil {
			held, err = r.protection.arm(setup, &policy)
		}
		if err != nil {
			r.state = tunnelRunState{State: "error", Revision: plan.Revision, KillSwitch: &killSwitch,
				Error: publicError(err), ProtectionHeld: held}
			return err
		}
		protectedPolicy = &policy
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.state = tunnelRunState{State: "connecting", Revision: plan.Revision, KillSwitch: &killSwitch,
		ProtectionHeld: protectedPolicy != nil}
	r.cancel = cancel
	r.done = make(chan struct{})
	go r.run(ctx, s, plan, killSwitch, protectedPolicy)
	return nil
}

func (r *tunnelRuntime) stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done == nil {
		if r.state.Error == errTunnelCleanupFailed.Error() {
			return errTunnelCleanupFailed
		}
		if r.protection != nil && r.state.ProtectionHeld {
			if err := r.protection.release(); err != nil {
				r.state.State, r.state.Error = "error", publicError(err)
				return err
			}
		}
		r.state = tunnelRunState{State: "stopped"}
		return nil
	}
	r.releaseRequested = true
	r.state.State = "stopping"
	r.cancel()
	return nil
}

func (r *tunnelRuntime) close() {
	r.mu.Lock()
	done := r.done
	if done != nil {
		r.cancel()
	}
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (r *tunnelRuntime) run(ctx context.Context, s store, plan tunnelPlan, killSwitch bool, protectedPolicy *tunnelPolicy) {
	var failure error
	finished := false
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		interrupted := ctx.Err() != nil
		r.cancel()
		if errors.Is(failure, errTunnelCleanupFailed) {
			r.state.State, r.state.Error = "error", errTunnelCleanupFailed.Error()
		} else if r.releaseRequested && r.state.ProtectionHeld {
			if err := r.protection.release(); err != nil {
				r.state.State, r.state.Error = "error", publicError(err)
			} else {
				r.state = tunnelRunState{State: "stopped"}
			}
		} else if r.state.ProtectionHeld && !errors.Is(failure, errTunnelProtectionFailed) {
			if interrupted || finished {
				failure = errTunnelInterrupted
			}
			r.state.State, r.state.Error = "blocked", publicError(failure)
		} else if r.state.ProtectionHeld {
			r.state.State, r.state.Error = "error", publicError(failure)
		} else if finished || r.state.State == "stopping" || r.ctx.Err() != nil {
			r.state = tunnelRunState{State: "stopped"}
		} else {
			r.state.State = "error"
			r.state.Error = publicError(failure)
		}
		close(r.done)
		r.cancel, r.done = nil, nil
		r.releaseRequested = false
	}()

	failure = errTunnelProfile
	var policy tunnelPolicy
	if protectedPolicy != nil {
		policy = *protectedPolicy
	} else {
		var err error
		policy, err = effectiveTunnelPolicy(ctx, s, plan)
		if err != nil {
			failure = err
			return
		}
	}
	policy.AllowFallback = !killSwitch
	candidates := s.resolveTunnelProfiles(plan.Profiles)
	next, remaining := 0, len(candidates)
	recovering, delay := false, tunnelFailoverDelay
	for remaining > 0 {
		if ctx.Err() != nil {
			return
		}
		index := next
		next, remaining = (next+1)%len(candidates), remaining-1
		candidate := candidates[index]
		if candidate.err != nil {
			continue
		}
		if recovering {
			r.mu.Lock()
			if ctx.Err() != nil {
				r.mu.Unlock()
				return
			}
			r.state.State, r.state.Priority, r.state.Active = "connecting", index+1, nil
			r.mu.Unlock()
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return
			}
			delay = min(2*delay, tunnelMaxFailoverDelay)
		}
		var connectedAt time.Time
		err := r.driver(ctx, policy, candidate.profile, func(state string) {
			if state == "connected" {
				connectedAt = time.Now()
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.state.State == "stopping" || ctx.Err() != nil {
				return
			}
			r.state.State, r.state.Priority = state, index+1
			if state == "connected" {
				r.state.Error = ""
				r.state.Active = &tunnelRunProfile{
					Subscription: plan.Profiles[index].Subscription,
					Name:         candidate.profile.Name, Host: candidate.profile.Host, Port: candidate.profile.Port,
				}
			}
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
		case errors.Is(err, errXrayUnavailable), errors.Is(err, errSocksUnavailable),
			errors.Is(err, errTunnelWatchdogFailed), errors.Is(err, errTunnelClassifierFailed),
			errors.Is(err, errTunnelPolicyPrepareFailed), errors.Is(err, errTunnelPolicyApplyFailed):
			failure = err
			return
		case !connectedAt.IsZero():
			if err == nil {
				finished = true
				return
			}
			failure = errTunnelInterrupted
			if !errors.Is(err, errTunnelInterrupted) || killSwitch && protectedPolicy == nil {
				return
			}
			// A briefly working replacement does not replenish the retry budget.
			// After a stable connection, try every other profile once in priority order.
			if time.Since(connectedAt) >= tunnelStablePeriod {
				remaining = len(candidates) - 1
				delay = tunnelFailoverDelay
			}
			recovering = true
		case recovering:
			// Preserve the original interruption if all replacements fail to start.
		case errors.Is(err, errXrayEndpointDenied), errors.Is(err, errXrayEndpointUnavailable):
			if failure == errTunnelProfile || failure == errTunnelStartFailed {
				failure = err
			}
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
