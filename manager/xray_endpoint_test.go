package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestXrayEndpointLiteralsAndLocalNetworks(t *testing.T) {
	ctx := context.Background()
	local := []netip.Prefix{netip.MustParsePrefix("45.67.89.10/24"), netip.MustParsePrefix("2a00:1450:1::12/64")}
	unexpectedLookup := func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("address literal or local name was passed to DNS")
		return nil, nil
	}
	for _, host := range []string{
		"127.0.0.1", "10.1.2.3", "100.64.1.2", "169.254.169.254", "198.18.6.1", "45.67.89.11",
		"::1", "fd00::1", "fe80::a%wan", "::ffff:127.0.0.1", "64:ff9b::a00:1", "2a00:1450:1::13", "server.local",
	} {
		if _, err := resolveXrayEndpoints(ctx, host, false, unexpectedLookup, local); !errors.Is(err, errXrayEndpointDenied) {
			t.Errorf("unexpected result for %q: %v", host, err)
		}
	}
	for _, host := range []string{"::ffff:1.1.1.1", "2606:4700:4700::1111"} {
		want := []netip.Addr{netip.MustParseAddr(host).Unmap()}
		if got, err := resolveXrayEndpoints(ctx, host, false, unexpectedLookup, local); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("public address %q: %v, %v", host, got, err)
		}
	}
}

func TestXrayEndpointDNSPinsLiteralAndRejectsChangedAnswers(t *testing.T) {
	ctx := context.Background()
	v4 := netip.MustParseAddr("1.1.1.1")
	v6 := netip.MustParseAddr("2606:4700:4700::1111")
	answers := []netip.Addr{v6, v4, v4}
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != "endpoint.example." {
			t.Fatalf("unexpected lookup: %s %s", network, host)
		}
		return answers, nil
	}
	if got, err := resolveXrayEndpoints(ctx, "endpoint.example", false, lookup, nil); err != nil ||
		!reflect.DeepEqual(got, []netip.Addr{v6, v4}) {
		t.Fatalf("dual-stack lookup: %v, %v", got, err)
	}
	pinned, err := resolveXrayEndpoints(ctx, "endpoint.example", true, lookup, nil)
	if err != nil || !reflect.DeepEqual(pinned, []netip.Addr{v4}) {
		t.Fatalf("IPv4-only lookup: %v, %v", pinned, err)
	}
	answers = []netip.Addr{v4, netip.MustParseAddr("fd00::2")}
	if _, err := resolveXrayEndpoints(ctx, "endpoint.example", true, lookup, nil); !errors.Is(err, errXrayEndpointDenied) {
		t.Fatalf("accepted mixed answers: %v", err)
	}
	answers = []netip.Addr{v6}
	if _, err := resolveXrayEndpoints(ctx, "endpoint.example", true, lookup, nil); !errors.Is(err, errXrayEndpointUnavailable) {
		t.Fatalf("accepted IPv6-only endpoint for the packaged IPv4 tunnel: %v", err)
	}

	node, err := readProbeProfile(ctx, strings.NewReader(fixtureLink(443, "fixture")))
	if err != nil {
		t.Fatal(err)
	}
	node.Host = pinned[0].String()
	config, err := previewXrayConfig(ctx, node, "fixture-wan", 22000,
		previewResolver{Address: "1.1.1.1", Host: "resolver.example"}, tunnelPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	defer clear(config)
	var parsed struct {
		Outbounds []struct {
			Settings       struct{ Address string }
			StreamSettings struct {
				RealitySettings struct{ ServerName string }
				Sockopt         struct{ Interface string }
			}
		}
	}
	if err := json.Unmarshal(config, &parsed); err != nil || len(parsed.Outbounds) != 1 {
		t.Fatalf("could not read pinned Xray config: %v", err)
	}
	outbound := parsed.Outbounds[0]
	if outbound.Settings.Address != v4.String() || outbound.StreamSettings.RealitySettings.ServerName != node.SNI ||
		outbound.StreamSettings.Sockopt.Interface != "fixture-wan" {
		t.Fatal("pinning the endpoint changed the SNI or WAN binding")
	}
	if binary := os.Getenv("REALITY_TEST_XRAY"); binary != "" {
		if err := testXrayConfig(ctx, binary, config); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProbeXrayRejectsLocalEndpointBeforeStartingXray(t *testing.T) {
	link := strings.Replace(fixtureLink(443, "fixture"), "@fixture.example:", "@127.0.0.1:", 1)
	args := []string{"probe-xray", "--from-stdin", "--xray", filepath.Join(t.TempDir(), "no-xray")}
	if _, err := run(context.Background(), args, strings.NewReader(link)); !errors.Is(err, errXrayEndpointDenied) {
		t.Fatalf("probe did not reject the local profile before starting Xray: %v", err)
	}
}
