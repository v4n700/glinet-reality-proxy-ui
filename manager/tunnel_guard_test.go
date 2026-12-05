package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
)

func TestKillSwitchRulesKeepLocalAccess(t *testing.T) {
	guard := savedTunnelGuard{
		ID: "0123456789abcdef01234567", Revision: 1, LAN: "br-lan",
		Subnet: netip.MustParsePrefix("192.0.2.0/24"),
		Source: tunnelSource{Mode: "exclude", Devices: []string{"02:00:00:00:00:01"}}, AllTargets: true,
	}
	if !guard.valid() {
		t.Fatal("valid guard was rejected")
	}
	rules := guard.rules(false)
	for _, expected := range []string{
		`oifname != "br-lan" ip daddr != 192.0.2.0/24 drop`,
		`oifname != "br-lan" meta nfproto ipv6 drop`,
		`ether saddr != { 02:00:00:00:00:01 } tcp dport 53 drop`,
		`ether saddr != { 02:00:00:00:00:01 } udp dport 53 drop`,
	} {
		if !strings.Contains(rules, expected) {
			t.Errorf("guard rules missing %q", expected)
		}
	}
	guard.AllTargets = false
	guard.Source.Mode = "include"
	guard.IPv4 = []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("198.51.100.1/32")}
	if !guard.valid() {
		t.Fatal("valid IPv4 split guard was rejected")
	}
	rules = guard.rules(false)
	if !strings.Contains(rules, "ether saddr { 02:00:00:00:00:01 }") ||
		!strings.Contains(rules, "flags interval; auto-merge;") ||
		!strings.Contains(rules, "{ 198.51.100.0/24, 198.51.100.1/32 }") ||
		!strings.Contains(rules, "ip daddr @protected4 drop") || strings.Contains(rules, "dport 53") {
		t.Fatalf("IPv4 split guard did not preserve the destination scope:\n%s", rules)
	}
	if deletion := guard.rules(true); deletion != "add table inet glinet_reality_0123456789abcdef01234567\ndelete table inet glinet_reality_0123456789abcdef01234567\n" {
		t.Fatalf("unexpected cleanup scope:\n%s", deletion)
	}
	guard.IPv4 = nil
	guard.DomainDNS = true
	if !guard.valid() {
		t.Fatal("valid domain-only guard was rejected")
	}
	rules = guard.rules(false)
	if !strings.Contains(rules, "{ "+domainAliasPool.String()+" }") ||
		!strings.Contains(rules, "ip daddr @protected4 drop") ||
		!strings.Contains(rules, `ether saddr { 02:00:00:00:00:01 } udp dport 53 drop`) ||
		strings.Contains(rules, "198.51.100.") || strings.Contains(rules, "meta nfproto ipv6 drop") {
		t.Fatalf("domain guard should protect only the alias pool and the stock DNS listener:\n%s", rules)
	}
}

func TestMixedKillSwitchRestoresScopedIPv6Rules(t *testing.T) {
	guard := savedTunnelGuard{
		ID: "0123456789abcdef01234567", Revision: 8, LAN: "br-lan",
		Subnet:    netip.MustParsePrefix("192.0.2.0/24"),
		Source:    tunnelSource{Mode: "include", Devices: []string{"02:00:00:00:00:01"}},
		DomainDNS: true,
		IPv4:      []netip.Prefix{netip.MustParsePrefix("198.51.100.10/32")},
		IPv6:      []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/48"), netip.MustParsePrefix("2001:db8:2::7/128")},
	}
	data, err := json.Marshal(guard)
	if err != nil {
		t.Fatal(err)
	}
	var restored savedTunnelGuard
	if err := json.Unmarshal(data, &restored); err != nil || !restored.valid() {
		t.Fatalf("mixed protection could not be restored: %v", err)
	}
	rules := restored.rules(false)
	for _, expected := range []string{
		"protected4 { 198.18.0.0/15, 198.51.100.10/32 }",
		"protected6 { type ipv6_addr; flags interval; auto-merge; }",
		"protected6 { 2001:db8:1::/48, 2001:db8:2::7/128 }",
		`iifname "br-lan" ether saddr { 02:00:00:00:00:01 } oifname != "br-lan" ip6 daddr @protected6 drop`,
	} {
		if !strings.Contains(rules, expected) {
			t.Errorf("mixed guard rules missing %q", expected)
		}
	}
	if strings.Contains(rules, "meta nfproto ipv6 drop") {
		t.Fatalf("mixed guard blocks unrelated IPv6 forwarding:\n%s", rules)
	}
	restored.IPv6 = []netip.Prefix{netip.MustParsePrefix("::ffff:192.0.2.1/128")}
	if restored.valid() {
		t.Fatal("IPv4-mapped prefix accepted in IPv6 guard")
	}
}

func TestGuardDNSRestoresOnlyValidatedSettings(t *testing.T) {
	guard := savedTunnelGuard{
		ID: "0123456789abcdef01234567", Revision: 8, LAN: "br-lan",
		Subnet:    netip.MustParsePrefix("192.0.2.0/24"),
		Source:    tunnelSource{Mode: "all"},
		DomainDNS: true,
		DNS: &savedGuardDNS{
			Gateway: netip.MustParseAddr("192.0.2.1"), BasePort: 22000,
			Domains: []string{"protected.example", "*.wildcard.example"},
		},
	}
	data, err := json.Marshal(guard)
	if err != nil {
		t.Fatal(err)
	}
	var restored savedTunnelGuard
	if err := json.Unmarshal(data, &restored); err != nil || !restored.valid() {
		t.Fatalf("managed DNS settings did not survive restore: %v", err)
	}
	rules := restored.rules(false)
	if !strings.Contains(rules, `iifname != { "lo", "br-lan" } udp dport 22003 drop`) ||
		!strings.Contains(rules, `iifname "br-lan" udp dport 53 drop`) {
		t.Fatalf("DNS protection rules lost the interface or port scope:\n%s", rules)
	}
	for _, invalid := range []savedGuardDNS{
		{Gateway: netip.MustParseAddr("203.0.113.1"), BasePort: 22000, Domains: guard.DNS.Domains},
		{Gateway: guard.DNS.Gateway, BasePort: 50, Domains: guard.DNS.Domains},
		{Gateway: guard.DNS.Gateway, BasePort: 22000, Domains: []string{"bad.example/127.0.0.1"}},
	} {
		restored.DNS = &invalid
		if restored.valid() {
			t.Errorf("invalid managed DNS settings accepted: %+v", invalid)
		}
	}
	restored.DNS = nil
	if !restored.valid() || strings.Contains(restored.rules(false), "22003") {
		t.Fatal("an older held domain session must restore its original guard without a DNS listener")
	}
}

type testTunnelGuard struct {
	held bool
	arms int
}

func (g *testTunnelGuard) arm(context.Context, *tunnelPolicy) (bool, error) {
	g.held = true
	g.arms++
	return true, nil
}

func (g *testTunnelGuard) release() error {
	g.held = false
	return nil
}

func TestTunnelArmsMixedPolicyBeforeProbing(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	synctest.Test(t, func(t *testing.T) {
		probed := false
		guard := &testTunnelGuard{}
		runtime := newTunnelRuntime(context.Background(), func(_ context.Context, policy tunnelPolicy, _ profile, _ func(string)) error {
			if !guard.held || len(policy.Domains) != 1 || len(policy.IPv4) != 1 || len(policy.IPv6) != 1 {
				t.Errorf("mixed policy started without protection for all its destinations: %+v", policy)
			}
			probed = true
			return errTunnelStartFailed
		})
		runtime.protection = guard
		if err := runtime.start(s, 1); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if state := runtime.status(); state.State != "blocked" || state.Error != errTunnelStartFailed.Error() || !probed || !guard.held {
			t.Fatalf("mixed protection was lost after a failed connection: %+v", state)
		}
	})
}

func TestIPv6OnlyKillSwitchRequiresReachableDestination(t *testing.T) {
	policy := tunnelPolicy{IPv6: []netip.Prefix{netip.MustParsePrefix("2001:db8::1/128")}}
	if err := validateProtectedPolicy(policy); !errors.Is(err, errTunnelIPv6Protection) {
		t.Fatalf("IPv6-only plan would report a connected tunnel without a reachable destination: %v", err)
	}
	policy.Domains = []string{"fixture.example"}
	if err := validateProtectedPolicy(policy); err != nil {
		t.Fatal(err)
	}
}

func TestTunnelGuardSurvivesDriverAndControllerExit(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	plan, err := s.loadTunnelPlan()
	if err != nil {
		t.Fatal(err)
	}
	plan.AllTargets = true
	if err := s.writeTunnelPlan(plan); err != nil {
		t.Fatal(err)
	}
	for _, shutdown := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			guard := &testTunnelGuard{}
			runtime := newTunnelRuntime(context.Background(), func(ctx context.Context, _ tunnelPolicy, _ profile, report func(string)) error {
				if !guard.held {
					t.Error("driver started before protection was installed")
				}
				if shutdown {
					report("connected")
					<-ctx.Done()
					return ctx.Err()
				}
				return errTunnelStartFailed
			})
			runtime.protection = guard
			if err := runtime.start(s, 1); err != nil {
				t.Fatal(err)
			}
			if !runtime.status().ProtectionHeld {
				t.Fatal("start returned before the state recorded the guard")
			}
			synctest.Wait()
			if shutdown {
				if err := runtime.start(s, 1); err != nil {
					t.Fatalf("repeat start while connected: %v", err)
				}
				runtime.close()
			}
			if state := runtime.status(); state.State != "blocked" || !state.ProtectionHeld || !guard.held {
				t.Fatalf("protection was not retained: %+v", state)
			}
			if err := runtime.start(s, 1); !errors.Is(err, errTunnelProtectionHeld) {
				t.Fatalf("replaced an existing guard: %v", err)
			}
			if err := runtime.stop(); err != nil || guard.held || runtime.status().State != "stopped" {
				t.Fatalf("explicit Stop did not release protection: %v, status %+v", err, runtime.status())
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		guard := &testTunnelGuard{}
		cleaned := make(chan struct{})
		runtime := newTunnelRuntime(context.Background(), func(ctx context.Context, _ tunnelPolicy, _ profile, report func(string)) error {
			report("connected")
			<-ctx.Done()
			<-cleaned
			return ctx.Err()
		})
		runtime.protection = guard
		if err := runtime.start(s, 1); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := runtime.stop(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !guard.held || runtime.status().State != "stopping" {
			t.Fatal("explicit Stop released protection before driver cleanup")
		}
		close(cleaned)
		synctest.Wait()
		if guard.held || runtime.status().State != "stopped" {
			t.Fatal("the guard remained after explicit Stop and successful cleanup")
		}
	})
}
