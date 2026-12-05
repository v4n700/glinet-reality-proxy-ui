package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

//go:embed testdata/guard-packets.sh
var guardPacketScript string

//go:embed testdata/domain-packets.sh
var domainPacketScript string

func TestKillSwitchLinuxPackets(t *testing.T) {
	if os.Getenv("REALITY_TEST_NETNS") != "1" {
		t.Skip("set REALITY_TEST_NETNS=1 on an isolated Linux test host")
	}
	guard := savedTunnelGuard{
		ID: "0123456789abcdef01234567", Revision: 8, LAN: "br-lan",
		Subnet:    netip.MustParsePrefix("192.0.2.0/24"),
		Source:    tunnelSource{Mode: "include", Devices: []string{"02:00:00:00:00:01"}},
		DomainDNS: true,
		IPv4:      []netip.Prefix{netip.MustParsePrefix("198.51.100.10/32")},
		IPv6:      []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/48")},
		DNS:       &savedGuardDNS{Gateway: netip.MustParseAddr("192.0.2.1"), BasePort: 22000, Domains: []string{"protected.example"}},
	}
	data, err := json.Marshal(guard)
	if err != nil {
		t.Fatal(err)
	}
	var restored savedTunnelGuard
	if err := json.Unmarshal(data, &restored); err != nil || !restored.valid() {
		t.Fatalf("restore fixture: %v", err)
	}
	work := t.TempDir()
	if err := os.Chmod(work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(work, tunnelGuardFile), guard); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"guard.nft": guard.rules(false), "restore.nft": restored.rules(false), "release.nft": restored.rules(true)}
	if binary := os.Getenv("REALITY_TEST_PACKET_XRAY"); binary != "" {
		policy := tunnelPolicy{Source: guard.Source, Domains: []string{"protected.example"}, IPv4: guard.IPv4, IPv6: guard.IPv6}
		writeDomainPacketFixture(t, work, policy)
		files["domain-packets.sh"] = domainPacketScript
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", "-m", "-n", "--propagation", "private",
		"/bin/sh", "-ec", guardPacketScript, "guard-packets", work)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "REALITY_TEST_PACKET_BINARY="+executable)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated packet check: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}

func TestPacketXrayEndpointRoute(t *testing.T) {
	if os.Getenv("REALITY_TEST_NETNS") != "1" || os.Getenv("REALITY_TEST_PACKET_ENDPOINT") != "1" {
		t.Skip("packet test endpoint routes")
	}
	ctx := context.Background()
	for _, address := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		endpoint := netip.MustParseAddr(address)
		if err := checkXrayEndpointRoute(ctx, endpoint, "uplink"); err != nil {
			t.Errorf("WAN route to %s was rejected: %v", endpoint, err)
		}
		if err := checkXrayEndpointRoute(ctx, endpoint, "br-lan"); err == nil {
			t.Errorf("accepted a route to %s through the wrong interface", endpoint)
		}
	}
	if err := checkXrayEndpointRoute(ctx, netip.MustParseAddr("9.9.9.9"), "uplink"); err != errXrayEndpointDenied {
		t.Fatalf("accepted a public address assigned to the gateway: %v", err)
	}
}

func TestPacketListenerOwnership(t *testing.T) {
	if os.Getenv("REALITY_TEST_NETNS") != "1" {
		t.Skip("isolated listener test")
	}
	raw := os.Getenv("REALITY_TEST_PACKET_LISTENER_PID")
	if raw == "" {
		t.Skip("set by the packet fixture after starting a listener")
	}
	pid, err := strconv.Atoi(raw)
	if err != nil || pid < 2 {
		t.Fatal("invalid fixture PID")
	}
	loopback := [4]byte{127, 0, 0, 1}
	listeners := []localListener{{"tcp", loopback, 22000}, {"udp", loopback, 22000}, {"udp", loopback, 22002},
		{"tcp", loopback, 22004}, {"udp", loopback, 22004}}
	if os.Getenv("REALITY_TEST_PACKET_CLASSIFIER") == "1" {
		listeners = dnsListeners([4]byte{192, 0, 2, 1}, 22003)
	}
	if !waitOwnedListeners(t.Context(), pid, listeners...) {
		t.Fatal("fixture process did not own all required listeners")
	}
	if ownsListeners(os.Getpid(), listeners...) {
		t.Fatal("listeners were accepted for a process that did not open them")
	}
}

func TestPacketGuardFirewallRepair(t *testing.T) {
	root := os.Getenv("REALITY_TEST_PACKET_FIREWALL_REPAIR")
	if os.Getenv("REALITY_TEST_NETNS") != "1" || root == "" {
		t.Skip("packet test firewall repair")
	}
	ctx, cancel := context.WithTimeout(context.Background(), leaseRenewInterval+10*time.Second)
	defer cancel()
	protection := packagedProtection{root: root, ctx: ctx}
	lock, err := protection.lock()
	if err != nil {
		t.Fatalf("lock guard fixture: %v", err)
	}
	_ = lock.Unlock()
	state, err := protection.load()
	if err != nil || state.ID == "" {
		t.Fatalf("load guard fixture: %v", err)
	}
	if err := protection.installFirewall(ctx, state); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); <-protection.firewallDone }()
	want, err := guardFirewallSnapshot(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	rules := "add table inet fixture_stock\nflush chain inet glinet_reality_" + state.ID + " forward\n"
	if err := runGuardRules(ctx, rules); err != nil {
		t.Fatal("could not model disappearance of the owned chain rules")
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			current, err := guardFirewallSnapshot(context.Background(), state)
			t.Fatalf("owned nftables rules were not restored: %v\nwant:\n%s\ngot:\n%s", err, want, current)
		case <-ticker.C:
			current, err := guardFirewallSnapshot(ctx, state)
			if err == nil && bytes.Equal(want, current) {
				if err := exec.CommandContext(ctx, "/usr/sbin/nft", "list", "table", "inet", "fixture_stock").Run(); err != nil {
					t.Fatal("unrelated nftables table was lost during repair")
				}
				return
			}
		}
	}
}

func writeDomainPacketFixture(t *testing.T, work string, policy tunnelPolicy) {
	t.Helper()
	ctx := context.Background()
	node, err := readProbeProfile(ctx, strings.NewReader(fixtureLink(443, "fixture")))
	if err != nil {
		t.Fatal(err)
	}
	config, err := previewXrayConfig(ctx, node, "", 22000,
		previewResolver{Address: "203.0.113.2", Host: "dns.example"}, policy)
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(config, &fixture); err != nil {
		t.Fatal(err)
	}
	// Send matches to a second port on the same origin. The response identifies
	// the route without connecting to a public REALITY peer.
	fixture["outbounds"].([]any)[1] = map[string]any{"tag": "reality", "protocol": "freedom",
		"settings": map[string]string{"redirect": "198.51.100.11:18081"}}
	config, err = json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePolicyInputs(work, policy, config); err != nil {
		t.Fatal(err)
	}
	fixture["outbounds"].([]any)[1].(map[string]any)["settings"] = map[string]string{"redirect": "198.51.100.11:18082"}
	replacement, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "xray-replacement.json"), replacement, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "domain-alias-pool"), []byte(domainAliasPool.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPacketHTTPFixture(t *testing.T) {
	if os.Getenv("REALITY_TEST_NETNS") != "1" || os.Getenv("REALITY_TEST_PACKET_ORIGIN") != "1" {
		t.Skip("packet test fixture origin")
	}
	serve := func(address, marker string) {
		server := &http.Server{Addr: address, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(marker))
		})}
		if err := server.ListenAndServe(); err != nil {
			t.Error(err)
		}
	}
	go serve("0.0.0.0:18081", "tproxy")
	go serve("0.0.0.0:18082", "replacement")
	serve("0.0.0.0:18080", "direct")
}

func TestPacketGuardDNSProbe(t *testing.T) {
	if os.Getenv("REALITY_TEST_NETNS") != "1" || os.Getenv("REALITY_TEST_PACKET_GUARD_PROBE") != "1" {
		t.Skip("packet test guard DNS probe")
	}
	state := savedTunnelGuard{
		ID:  "0123456789abcdef01234567",
		DNS: &savedGuardDNS{Gateway: netip.MustParseAddr("192.0.2.1"), BasePort: 22000},
	}
	if err := probeGuardDNS(context.Background(), state); err != nil {
		t.Fatal(err)
	}
}
