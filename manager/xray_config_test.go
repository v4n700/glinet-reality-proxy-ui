package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestXrayConfigPreservesImportedRealityProfile(t *testing.T) {
	ctx := context.Background()
	imported, err := importFeed(ctx, []byte(fixtureLink(443, "Finland")), fixtureSettings())
	if err != nil || len(imported.profiles) != 1 {
		t.Fatalf("importing test profile: %v", err)
	}
	node := imported.profiles[0]
	data, err := xrayConfig(ctx, node, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Outbounds []struct {
			Protocol string
			Settings struct {
				Address string
				Port    uint16
				ID      string
				Flow    string
			}
			StreamSettings struct {
				Method          string
				Security        string
				RealitySettings struct {
					ServerName  string
					PublicKey   string
					ShortID     string
					Fingerprint string
				}
				Sockopt map[string]any
			}
		}
	}
	if err := json.Unmarshal(data, &config); err != nil || len(config.Outbounds) != 1 {
		t.Fatalf("expected one outbound: %v", err)
	}
	outbound := config.Outbounds[0]
	if outbound.Protocol != "vless" || outbound.Settings.Address != node.Host ||
		outbound.Settings.Port != node.Port || outbound.Settings.ID != node.UUID || outbound.Settings.Flow != node.Flow {
		t.Fatal("VLESS fields changed while generating the Xray configuration")
	}
	stream := outbound.StreamSettings
	reality := stream.RealitySettings
	if stream.Method != "raw" || stream.Security != "reality" || reality.ServerName != node.SNI ||
		reality.PublicKey != node.PublicKey || reality.ShortID != node.ShortID || reality.Fingerprint != node.Fingerprint {
		t.Fatal("REALITY transport fields changed while generating the Xray configuration")
	}
	if _, ok := stream.Sockopt["mark"]; ok {
		t.Fatal("isolated configuration must omit the upstream fwmark")
	}
	data, err = xrayConfig(ctx, node, nil, "wan-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &config); err != nil || len(config.Outbounds) != 1 {
		t.Fatalf("expected one outbound with interface binding: %v", err)
	}
	if config.Outbounds[0].StreamSettings.Sockopt["interface"] != "wan-test" {
		t.Fatal("isolated configuration must preserve the selected outbound interface")
	}
}

func TestCheckXrayWithPackagedCore(t *testing.T) {
	binary := os.Getenv("REALITY_TEST_XRAY")
	if binary == "" {
		t.Skip("set REALITY_TEST_XRAY to the verified Xray binary")
	}
	ctx := context.Background()
	s := store{
		root: t.TempDir(), now: time.Now,
		get: func(context.Context, string) ([]byte, error) {
			return []byte(fixtureLink(443, "Finland")), nil
		},
	}
	const subscriptionID = "fixture"
	if _, err := s.configure(subscriptionID, fixtureSettings()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.refresh(ctx, subscriptionID, true); err != nil {
		t.Fatal(err)
	}
	profiles, err := s.panelProfiles(subscriptionID, 0)
	if err != nil || len(profiles.Nodes) != 1 {
		t.Fatalf("read fixture profile: %v", err)
	}
	args := []string{"check-xray", "--root", s.root, "--id", subscriptionID, "--xray", binary, "--profile", profiles.Nodes[0].ID}
	if result, err := run(ctx, args, nil); err != nil || result.State != "xray-config-valid" {
		t.Fatalf("Xray validation: state=%q error=%v", result.State, err)
	}
	args[len(args)-1] = strings.Repeat("0", 64)
	if _, err := run(ctx, args, nil); !errors.Is(err, errProfileMissing) {
		t.Fatalf("unknown profile: %v", err)
	}
}
