package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTunnelPanelRuntimeTracksReadinessAndCleanup(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var tried []uint16
		crashed := make(chan struct{})
		released := make(chan struct{})
		s.tunnel = newTunnelRuntime(ctx, func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) error {
			tried = append(tried, node.Port)
			if policy.Revision != 1 || policy.AllowFallback || !reflect.DeepEqual(policy.Domains, []string{"fixture.example"}) {
				t.Error("runtime received the wrong policy")
			}
			if len(tried) == 1 {
				return errTunnelStartFailed
			}
			report("connected")
			<-crashed
			report("blocked")
			<-ctx.Done()
			<-released
			return nil
		})
		request := func(data string) panelReply { return runPanel(ctx, s, strings.NewReader(data)) }
		if reply := request(`{"action":"start_tunnel","revision":2}`); reply.Error != errTunnelConflict.Error() {
			t.Fatalf("stale revision accepted: %+v", reply)
		}
		if reply := request(`{"action":"start_tunnel","revision":1}`); reply.Error != "" {
			t.Fatalf("startup request failed: %+v", reply)
		}
		synctest.Wait()
		if state := s.tunnel.status(); state.State != "connected" || state.Priority != 2 || len(tried) != 2 {
			t.Fatalf("startup result: %+v, attempted ports %v", state, tried)
		}
		if setting := s.tunnel.status().KillSwitch; setting == nil || !*setting {
			t.Fatal("existing plans must start with Kill Switch enabled")
		}
		if active := request(`{"action":"tunnel_status"}`).Run.Active; active == nil || active.Name != "Sweden" || active.Port != 8443 || active.Host == "" {
			t.Fatalf("wrong connected profile: %+v", active)
		}
		_ = request(`{"action":"start_tunnel","revision":1}`)
		close(crashed)
		synctest.Wait()
		if state := s.tunnel.status(); state.State != "blocked" || state.Error != errTunnelInterrupted.Error() || state.Active != nil {
			t.Fatalf("crash state: %+v", state)
		}
		if reply := request(`{"action":"stop_tunnel"}`); reply.Run == nil || reply.Run.State != "stopping" {
			t.Fatalf("stop reported before cleanup finished: %+v", reply.Run)
		}
		synctest.Wait()
		if reply := request(`{"action":"start_tunnel","revision":1}`); reply.Error != errBusy.Error() {
			t.Fatalf("start while stopping: %+v", reply)
		}
		close(released)
		synctest.Wait()
		if state := s.tunnel.status(); state.State != "stopped" || len(tried) != 2 {
			t.Fatalf("cleanup result: %+v, attempted ports %v", state, tried)
		}
	})
}

func TestKillSwitchPanelSettingAppliesOnNextStart(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var attempts []bool
		s.tunnel = newTunnelRuntime(ctx, func(ctx context.Context, policy tunnelPolicy, _ profile, report func(string)) error {
			attempts = append(attempts, policy.AllowFallback)
			report("connected")
			<-ctx.Done()
			return ctx.Err()
		})
		call := func(input string) panelReply { return runPanel(ctx, s, strings.NewReader(input)) }
		if reply := call(`{"action":"tunnel_options"}`); reply.KillSwitch == nil || !*reply.KillSwitch {
			t.Fatalf("unexpected default: %+v", reply)
		}
		if reply := call(`{"action":"set_kill_switch"}`); reply.Error != errTunnelSettings.Error() {
			t.Fatalf("accepted missing setting: %+v", reply)
		}
		if reply := call(`{"action":"start_tunnel","revision":1}`); reply.Error != "" {
			t.Fatalf("start failed: %+v", reply)
		}
		synctest.Wait()
		if reply := call(`{"action":"set_kill_switch","enabled":false}`); reply.KillSwitch == nil || *reply.KillSwitch {
			t.Fatalf("switch was not saved: %+v", reply)
		}
		if enabled, err := (store{root: s.root}).loadKillSwitch(); enabled || err != nil {
			t.Fatalf("saved switch was not read back: %t, %v", enabled, err)
		}
		if state := s.tunnel.status(); state.KillSwitch == nil || !*state.KillSwitch || state.State != "connected" {
			t.Fatalf("editing changed the active connection: %+v", state)
		}
		call(`{"action":"stop_tunnel"}`)
		synctest.Wait()
		if reply := call(`{"action":"start_tunnel","revision":1}`); reply.Error != "" {
			t.Fatalf("restart failed: %+v", reply)
		}
		synctest.Wait()
		if state := s.tunnel.status(); state.KillSwitch == nil || *state.KillSwitch || !reflect.DeepEqual(attempts, []bool{false, true}) {
			t.Fatalf("restart did not use the saved switch: %+v, fallback flags %v", state, attempts)
		}
	})
}

func TestPreviewHealthRequiresConsecutiveFailures(t *testing.T) {
	var health previewHealth
	for _, sample := range []error{errProbeTimeout, nil, errProbeTimeout, errTunnelClassifierFailed, errProbeTimeout} {
		if err := health.observe(sample); err != nil {
			t.Fatalf("unrelated or separated failures confirmed an interruption: %v", err)
		}
	}
	if !errors.Is(health.observe(errProbeTimeout), errTunnelInterrupted) {
		t.Fatal("two consecutive failures did not confirm an interruption")
	}
	if health.observe(errTunnelClassifierFailed) != nil ||
		!errors.Is(health.observe(errTunnelClassifierFailed), errTunnelClassifierFailed) {
		t.Fatal("a local classifier failure was treated as a profile failure")
	}
}

func TestTunnelFailoverWaitsForCleanupAndKeepsProtection(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	for _, stopDuringBackoff := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			guard := &testTunnelGuard{}
			failFirst, cleanupDone := make(chan struct{}), make(chan struct{})
			var tried []uint16
			var initialPolicy tunnelPolicy
			runtime := newTunnelRuntime(context.Background(), func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) error {
				tried = append(tried, node.Port)
				if !guard.held || guard.arms != 1 || policy.AllowFallback {
					t.Error("profile attempt did not retain the original protection")
				}
				report("connected")
				if node.Port == 443 {
					initialPolicy = policy
					<-failFirst
					report("blocked")
					<-cleanupDone
					return errTunnelInterrupted
				}
				if !reflect.DeepEqual(policy, initialPolicy) {
					t.Error("switch changed the protected routing or DNS policy")
				}
				<-ctx.Done()
				return ctx.Err()
			})
			runtime.protection = guard
			if err := runtime.start(s, 1); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			close(failFirst)
			synctest.Wait()
			if state := runtime.status(); state.State != "blocked" || state.Active != nil ||
				!state.ProtectionHeld || len(tried) != 1 {
				t.Errorf("replacement started before previous cleanup: %+v, attempts %v", state, tried)
			}
			close(cleanupDone)
			synctest.Wait()
			if state := runtime.status(); state.State != "connecting" || state.Priority != 2 || !state.ProtectionHeld || len(tried) != 1 {
				t.Errorf("backoff state: %+v, attempts %v", state, tried)
			}
			if err := runtime.start(s, 1); err != nil {
				t.Errorf("repeat start while switching: %v", err)
			}
			if stopDuringBackoff {
				if err := runtime.stop(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(tunnelMaxFailoverDelay)
				synctest.Wait()
				if state := runtime.status(); state.State != "stopped" || guard.held || len(tried) != 1 {
					t.Fatalf("Stop during backoff: %+v, attempts %v", state, tried)
				}
				return
			}
			time.Sleep(tunnelFailoverDelay)
			synctest.Wait()
			time.Sleep(2 * tunnelStablePeriod)
			synctest.Wait()
			if state := runtime.status(); state.State != "connected" || state.Priority != 2 ||
				state.Active == nil || state.Active.Port != 8443 || !state.ProtectionHeld ||
				!reflect.DeepEqual(tried, []uint16{443, 8443}) {
				t.Errorf("replacement did not stay active: %+v, attempts %v", state, tried)
			}
			if err := runtime.stop(); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if state := runtime.status(); state.State != "stopped" || guard.held {
				t.Fatalf("manual stop failed after failover: %+v", state)
			}
		})
	}
}

func TestTunnelFailoverBoundsFlapping(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		var tried []uint16
		guard := &testTunnelGuard{}
		runtime := newTunnelRuntime(context.Background(), func(_ context.Context, _ tunnelPolicy, node profile, report func(string)) error {
			tried = append(tried, node.Port)
			report("connected")
			return errTunnelInterrupted
		})
		runtime.protection = guard
		if err := runtime.start(s, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * tunnelStablePeriod)
		synctest.Wait()
		if state := runtime.status(); state.State != "blocked" || !state.ProtectionHeld || !guard.held ||
			state.Active != nil || state.Error != errTunnelInterrupted.Error() ||
			!reflect.DeepEqual(tried, []uint16{443, 8443}) {
			t.Fatalf("exhausted candidates: %+v, attempts %v", state, tried)
		}
	})
}

func TestTunnelFailoverWrapsAfterStableConnection(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		failSecond := make(chan struct{})
		var tried []uint16
		runtime := newTunnelRuntime(context.Background(), func(ctx context.Context, _ tunnelPolicy, node profile, report func(string)) error {
			tried = append(tried, node.Port)
			switch len(tried) {
			case 1:
				return errTunnelStartFailed
			case 2:
				report("connected")
				<-failSecond
				return errTunnelInterrupted
			default:
				report("connected")
				<-ctx.Done()
				return ctx.Err()
			}
		})
		runtime.protection = &testTunnelGuard{}
		if err := runtime.start(s, 1); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(tunnelStablePeriod)
		close(failSecond)
		synctest.Wait()
		time.Sleep(tunnelFailoverDelay)
		synctest.Wait()
		if state := runtime.status(); state.State != "connected" || state.Priority != 1 ||
			!reflect.DeepEqual(tried, []uint16{443, 8443, 443}) {
			t.Errorf("priority wrap: %+v, attempts %v", state, tried)
		}
		if err := runtime.stop(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestTunnelFailoverStopsWhenCleanupCannotBeVerified(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		tried := 0
		guard := &testTunnelGuard{}
		runtime := newTunnelRuntime(context.Background(), func(_ context.Context, _ tunnelPolicy, _ profile, report func(string)) error {
			tried++
			report("connected")
			return errors.Join(errTunnelInterrupted, errTunnelCleanupFailed)
		})
		runtime.protection = guard
		if err := runtime.start(s, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(tunnelMaxFailoverDelay)
		synctest.Wait()
		if state := runtime.status(); state.State != "error" || state.Error != errTunnelCleanupFailed.Error() ||
			!state.ProtectionHeld || !guard.held || tried != 1 {
			t.Fatalf("unverified cleanup allowed another attempt: %+v, attempted %d profiles", state, tried)
		}
	})
}

func TestTunnelRuntimeRejectsConflictAndUnverifiedCleanup(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	for _, failure := range []error{errStockVPNActive, errTunnelCleanupFailed, errTunnelClassifierFailed, errTunnelPolicyApplyFailed} {
		t.Run(failure.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tried := 0
				runtime := newTunnelRuntime(context.Background(), func(context.Context, tunnelPolicy, profile, func(string)) error {
					tried++
					return failure
				})
				if err := runtime.start(s, 1); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if state := runtime.status(); state.State != "error" || state.Error != failure.Error() || tried != 1 {
					t.Fatalf("failure status: %+v, attempted %d profiles", state, tried)
				}
				if errors.Is(failure, errTunnelCleanupFailed) {
					runtime.stop()
					if err := runtime.start(s, 1); !errors.Is(err, errTunnelCleanupFailed) {
						t.Fatalf("start after unverified cleanup: %v", err)
					}
				}
			})
		})
	}
}

func TestTunnelRuntimeKeepsDNSFailureAfterLaterHTTPSFailure(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		tried := 0
		runtime := newTunnelRuntime(context.Background(), func(context.Context, tunnelPolicy, profile, func(string)) error {
			tried++
			if tried == 1 {
				return errTunnelDNSRelayFailed
			}
			return errTunnelStartFailed
		})
		if err := runtime.start(s, 1); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if state := runtime.status(); state.State != "error" || state.Error != errTunnelDNSRelayFailed.Error() || tried != 2 {
			t.Fatalf("failure status: %+v, attempted %d profiles", state, tried)
		}
	})
}
