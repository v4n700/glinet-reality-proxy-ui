package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/proxy"
)

func TestDomainAliasesWithXray(t *testing.T) {
	binary := os.Getenv("REALITY_TEST_XRAY")
	if binary == "" {
		t.Skip("set REALITY_TEST_XRAY to the verified Xray binary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer origin.Close()

	const protected = "protected.example"
	node, err := readProbeProfile(ctx, strings.NewReader(fixtureLink(443, "fixture")))
	if err != nil {
		t.Fatal(err)
	}
	policy := tunnelPolicy{
		Domains: []string{protected, "*.wildcard.example"},
		IPv4:    []netip.Prefix{netip.MustParsePrefix("198.51.100.10/32")},
	}
	encoded, err := previewXrayConfig(ctx, node, "", 22000,
		previewResolver{Address: "192.0.2.53", Host: "dns.example"}, policy)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(encoded, &config); err != nil {
		t.Fatal(err)
	}

	// Local SOCKS ingress supplies destination IPs without Linux TPROXY.
	// Replace the VLESS hop with a loopback origin to observe the route selected.
	inbounds := config["inbounds"].([]any)
	lan := inbounds[0].(map[string]any)
	lan["protocol"] = "socks"
	delete(lan, "settings")
	delete(lan, "streamSettings")
	config["inbounds"] = []any{lan, inbounds[2]}
	outbounds := config["outbounds"].([]any)
	outbounds[1] = map[string]any{"tag": "reality", "protocol": "freedom",
		"settings": map[string]string{"redirect": origin.Listener.Addr().String()}}

	socksPort := freeDomainTestPort(t)
	dnsPort := freeDomainTestPort(t)
	lan["port"] = socksPort
	inbounds[2].(map[string]any)["port"] = dnsPort
	encoded, err = json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "xray.json")
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	start := func() func() {
		coreCtx, stop := context.WithCancel(ctx)
		cmd := exec.CommandContext(coreCtx, binary, "run", "-c", path)
		if err := cmd.Start(); err != nil {
			stop()
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		closeCore := func() { stop(); <-done }
		t.Cleanup(closeCore)
		return closeCore
	}

	closeCore := start()
	alias := func(network, host string) string {
		t.Helper()
		reply, err := queryPreviewDNS(ctx, network, dnsPort, host, dnsmessage.TypeA)
		if err != nil || len(reply.Answers) != 1 {
			t.Fatalf("%s %s: expected one DNS alias, got %v (%v)", network, host, reply.Answers, err)
		}
		answer, ok := reply.Answers[0].Body.(*dnsmessage.AResource)
		if !ok || !domainAliasPool.Contains(netip.AddrFrom4(answer.A)) {
			t.Fatalf("unexpected DNS alias: %v", reply.Answers[0])
		}
		return netip.AddrFrom4(answer.A).String()
	}
	cached := alias("tcp4", protected)
	if other := alias("udp4", protected); other != cached {
		t.Fatalf("DNS transports returned different aliases: %s vs %s", cached, other)
	}
	alias("tcp4", "sub.wildcard.example")
	for _, query := range []struct {
		host string
		kind dnsmessage.Type
	}{
		{"ordinary.example", dnsmessage.TypeA},
		{"unprotected.example", dnsmessage.TypeA},
		{"wildcard.example", dnsmessage.TypeA},
		{protected, dnsmessage.TypeAAAA},
		{protected, 64}, // SVCB
		{protected, 65}, // HTTPS
	} {
		reply, err := queryPreviewDNS(ctx, "tcp4", dnsPort, query.host, query.kind)
		if err != nil || len(reply.Answers) != 0 {
			t.Fatalf("%s %s: expected an empty DNS answer, got %v (%v)", query.kind, query.host, reply.Answers, err)
		}
	}

	dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(socksPort)), nil, proxy.Direct)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{DialContext: dialer.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	checkRoute := func(ip string, allowed bool) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ip+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = protected
		response, err := client.Do(request)
		if response != nil {
			_ = response.Body.Close()
		}
		if (allowed && (err != nil || response.StatusCode != http.StatusNoContent)) || (!allowed && err == nil) {
			t.Fatalf("destination %s routed incorrectly: wanted origin=%t, got %v (%v)", ip, allowed, response, err)
		}
	}
	checkRoute(cached, true)
	checkRoute(cached, true)
	checkRoute("198.51.100.10", true)
	checkRoute("198.51.100.11", false)

	closeCore()
	start()
	if err := probePreviewDNS(ctx, "tcp4", dnsPort, "ordinary.example", false); err != nil {
		t.Fatal(err)
	}
	checkRoute(cached, false)
	checkRoute("198.51.100.10", true)
}

func freeDomainTestPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}
