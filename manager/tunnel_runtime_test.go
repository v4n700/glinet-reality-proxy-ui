package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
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
			if policy.Revision != 1 || !reflect.DeepEqual(policy.Domains, []string{"fixture.example"}) {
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
		_ = request(`{"action":"start_tunnel","revision":1}`)
		close(crashed)
		synctest.Wait()
		if state := s.tunnel.status(); state.State != "blocked" || state.Error != errTunnelInterrupted.Error() {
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
