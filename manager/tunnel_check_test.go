package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func savedCheckPlan(t *testing.T, links string) store {
	t.Helper()
	s := store{
		root: privateStoreDir(t), requireRoot: true, now: time.Now,
		get: func(context.Context, string) ([]byte, error) { return []byte(links), nil },
	}
	ctx := context.Background()
	const id = "test"
	if _, err := s.configure(id, fixtureSettings()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.refresh(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	profiles, err := s.panelProfiles(id, 0)
	if err != nil || len(profiles.Nodes) != 2 {
		t.Fatalf("profiles: %d %v", len(profiles.Nodes), err)
	}
	_, err = s.saveTunnelPlan(ctx, tunnelPlan{
		Profiles: []tunnelProfile{{Subscription: id, ID: profiles.Nodes[0].ID}, {Subscription: id, ID: profiles.Nodes[1].ID}},
		Source:   tunnelSource{Mode: "all"},
		Lists: []destinationList{
			{Name: "first", Enabled: true, Destinations: "fixture.example\n203.0.113.1\n2001:db8::1"},
			{Name: "second", Enabled: true, Destinations: "fixture.example\n203.0.113.1/32\n2001:db8::1/128"},
			{Name: "disabled", Enabled: false, Destinations: "ignore.example\n198.51.100.0/24"},
		},
	}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSavedTunnelCheckKeepsPrioritiesAndReportsFailures(t *testing.T) {
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	ctx := context.Background()
	var ports []uint16
	result, err := s.runTunnelCheck(ctx, true, func(_ context.Context, node profile) (summary, error) {
		ports = append(ports, node.Port)
		if node.Port == 443 {
			return summary{}, errProbeTimeout
		}
		return summary{HTTPSStatus: 200}, nil
	})
	if err != nil || result.Tunnel == nil || result.State != "tunnel-https-passed" ||
		result.Tunnel.Selected != 2 || !reflect.DeepEqual(ports, []uint16{443, 8443}) {
		t.Fatalf("selected tunnel: %+v %v", result.Tunnel, err)
	}
	report := result.Tunnel
	if report.Revision != 1 || report.Domains != 1 || report.Lists != 2 || report.IPv4 != 1 || report.IPv6 != 1 ||
		report.Attempts[0].Error != errProbeTimeout.Error() || report.Attempts[1].HTTPSStatus != 200 {
		t.Fatalf("check report: %+v", report)
	}
	result, err = s.runTunnelCheck(ctx, false, func(_ context.Context, node profile) (summary, error) {
		if node.Port == 8443 {
			return summary{}, errXrayConfig
		}
		return summary{}, nil
	})
	if err != nil || result.State != "tunnel-config-partial" || len(result.Tunnel.Attempts) != 2 {
		t.Fatalf("partial validation: %+v %v", result, err)
	}
	stops := 0
	_, err = s.runTunnelCheck(ctx, true, func(context.Context, profile) (summary, error) {
		stops++
		return summary{}, errXrayUnavailable
	})
	if !errors.Is(err, errXrayUnavailable) || stops != 1 {
		t.Fatalf("failed to stop after the runtime error: %d %v", stops, err)
	}
	result, err = s.runTunnelCheck(ctx, true, func(context.Context, profile) (summary, error) {
		return summary{}, errProbeHTTPS
	})
	if !errors.Is(err, errNoReachableTunnel) || result.Tunnel.Selected != 0 || len(result.Tunnel.Attempts) != 2 {
		t.Fatalf("exhausted candidates: %+v %v", result, err)
	}
}

func TestCheckSavedTransparentTunnelWithPackagedXray(t *testing.T) {
	binary := os.Getenv("REALITY_TEST_XRAY")
	if binary == "" {
		t.Skip("set REALITY_TEST_XRAY to the verified Xray binary")
	}
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	path := filepath.Join(s.root, "tunnel-plan.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := run(context.Background(), []string{"check-tunnel", "--root", s.root, "--xray", binary}, nil)
	if err != nil || result.Tunnel == nil || result.State != "tunnel-config-valid" || len(result.Tunnel.Attempts) != 2 {
		t.Fatalf("transparent configuration validation: %+v %v", result, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("configuration check modified the saved plan")
	}
	encoded, err := json.Marshal(result)
	if err != nil || strings.Contains(string(encoded), "fixture.example") || strings.Contains(string(encoded), "11111111-2222-4333-8444-555555555555") {
		t.Fatal("configuration check disclosed data from the saved plan")
	}
}

func TestPackagedXrayConfigWithSupportedFingerprints(t *testing.T) {
	binary := os.Getenv("REALITY_TEST_XRAY")
	if binary == "" {
		t.Skip("set REALITY_TEST_XRAY to the verified Xray binary")
	}
	for _, fingerprint := range []string{"chrome", "firefox"} {
		t.Run(fingerprint, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			node, err := readProbeProfile(ctx, strings.NewReader(fixtureLink(443, "Finland")))
			if err != nil {
				t.Fatal(err)
			}
			node.Fingerprint = fingerprint
			config, err := previewXrayConfig(ctx, node, "fixture-wan", 22000,
				previewResolver{Address: "192.0.2.53", Host: "dns.example"},
				tunnelPolicy{Domains: []string{"protected.example", "*.wildcard.example"}})
			if err != nil {
				t.Fatal(err)
			}
			if err := testXrayConfig(ctx, binary, config); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProbeSavedTunnelWithLocalRealityServer(t *testing.T) {
	binary := os.Getenv("REALITY_TEST_XRAY")
	if binary == "" {
		t.Skip("set REALITY_TEST_XRAY to the verified Xray binary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	decoy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMisdirectedRequest)
	}))
	decoy.EnableHTTP2 = true
	decoy.Config.ErrorLog = log.New(io.Discard, "", 0)
	decoy.StartTLS()
	defer decoy.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer origin.Close()

	const host = "127.0.0.1"
	reservation, err := net.Listen("tcp4", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	port := reservation.Addr().(*net.TCPAddr).Port
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const (
		sni     = "example.com"
		shortID = "0123"
		uuid    = "11111111-2222-4333-8444-555555555555"
	)
	originURL, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	originPort, err := strconv.Atoi(originURL.Port())
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, binary, "run", "-c", "stdin:")
	config, err := json.Marshal(map[string]any{
		"inbounds": []map[string]any{{
			"listen": host, "port": port, "protocol": "vless",
			"settings": map[string]any{"clients": []map[string]string{{"id": uuid, "flow": "xtls-rprx-vision"}}, "decryption": "none"},
			"streamSettings": map[string]any{
				"network": "raw", "security": "reality",
				"realitySettings": map[string]any{
					"target": decoy.Listener.Addr().String(), "serverNames": []string{sni},
					"privateKey": base64.RawURLEncoding.EncodeToString(key.Bytes()), "shortIds": []string{shortID},
				},
			},
		}},
		"outbounds": []map[string]any{
			{"tag": "reject", "protocol": "blackhole"},
			{"tag": "origin", "protocol": "freedom", "settings": map[string]any{"finalRules": []map[string]any{{
				"action": "allow", "network": "tcp", "ip": []string{host}, "port": originPort,
			}}}},
		},
		"routing": map[string]any{"rules": []map[string]any{{
			"type": "field", "ip": []string{host}, "port": originPort, "outboundTag": "origin",
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer clear(config)
	command.Stdin = bytes.NewReader(config)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { _ = command.Wait(); close(stopped) }()
	defer func() { cancel(); <-stopped }()
	if err := waitProbeSocks(ctx, net.JoinHostPort(host, strconv.Itoa(port)), stopped); err != nil {
		t.Fatalf("synthetic REALITY origin did not start: %v", err)
	}

	link := func(endpoint, title string) string {
		values := url.Values{
			"security": {"reality"}, "type": {"tcp"}, "flow": {"xtls-rprx-vision"}, "sni": {sni},
			"sid": {shortID}, "fp": {"firefox"}, "pbk": {base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())},
		}
		return (&url.URL{Scheme: "vless", User: url.User(uuid), Host: endpoint, RawQuery: values.Encode(), Fragment: title}).String()
	}
	first := link(decoy.Listener.Addr().String(), "Finland")
	second := link(net.JoinHostPort(host, strconv.Itoa(port)), "Sweden")
	s := savedCheckPlan(t, first+"\n"+second)
	result, err := s.runTunnelCheck(ctx, true, func(ctx context.Context, node profile) (summary, error) {
		return withXrayProbe(ctx, binary, node, "", func(ctx context.Context, client *http.Client) (summary, error) {
			fixtureTLS := origin.Client().Transport.(*http.Transport).TLSClientConfig
			client.Transport.(*http.Transport).TLSClientConfig = fixtureTLS.Clone()
			return probeHTTPS(ctx, client, origin.URL)
		})
	})
	if err != nil || result.Tunnel == nil || result.Tunnel.Selected != 2 || len(result.Tunnel.Attempts) != 2 ||
		result.Tunnel.Attempts[0].Error == "" || result.Tunnel.Attempts[1].HTTPSStatus != http.StatusCreated {
		t.Fatalf("REALITY probe did not fail over to the working origin: %+v %v", result.Tunnel, err)
	}
}
