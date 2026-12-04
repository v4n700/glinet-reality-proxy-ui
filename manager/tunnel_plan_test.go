package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestTunnelPlanPanelPersistsOnlyValidatedConfiguration(t *testing.T) {
	root := privateStoreDir(t)
	s := store{
		root: root, requireRoot: true, now: time.Now,
		get: func(context.Context, string) ([]byte, error) {
			return []byte(fixtureLink(443, "Finland") + "\n" + fixtureLink(8443, "Sweden")), nil
		},
	}
	call := func(request panelRequest) panelReply {
		t.Helper()
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		return runPanel(context.Background(), s, bytes.NewReader(body))
	}
	before := call(panelRequest{Action: "tunnel_plan"})
	if before.Plan == nil || before.Plan.Revision != 0 || before.Plan.Source.Mode != "all" {
		t.Fatalf("unexpected new configuration: %+v", before)
	}
	if _, err := run(context.Background(), []string{"compile-tunnel-policy", "--root", root}, nil); !errors.Is(err, errTunnelNotConfigured) {
		t.Fatalf("compilation without a saved plan did not fail: %v", err)
	}
	for _, action := range []panelRequest{
		{Action: "configure", ID: "fixture-provider", New: true, Source: sourceFixture, Interval: 6},
		{Action: "refresh", ID: "fixture-provider"},
	} {
		if result := call(action); result.Error != "" {
			t.Fatal(result.Error)
		}
	}
	profiles := call(panelRequest{Action: "profiles", ID: "fixture-provider"}).Profiles
	if profiles == nil || len(profiles.Nodes) != 2 {
		t.Fatal("profiles fixture was not imported")
	}
	plan := tunnelPlan{
		Profiles: []tunnelProfile{{Subscription: "fixture-provider", ID: profiles.Nodes[1].ID}, {Subscription: "fixture-provider", ID: profiles.Nodes[0].ID}},
		Source:   tunnelSource{Mode: "exclude", Devices: []string{"02:00:00:00:00:AF"}},
		Lists: []destinationList{
			{Name: " Video ", Enabled: true, Destinations: "Example.net.\n203.0.113.5/24\nexample.net # duplicate"},
			{Name: "Other", Enabled: true, Destinations: "*.Example.org\n203.0.113.0/24\n2001:db8::1\n2001:db8::1/128"},
			{Name: "Disabled", Enabled: false, Destinations: "disabled.example.net\n198.51.100.1"},
		},
	}
	subscription := filepath.Join(root, "fixture-provider", "settings.json")
	original, err := os.ReadFile(subscription)
	if err != nil {
		t.Fatal(err)
	}
	result := call(panelRequest{Action: "save_tunnel_plan", Plan: &plan})
	if result.Error != "" || result.Plan.Revision != 1 || result.Plan.Source.Devices[0] != "02:00:00:00:00:af" ||
		result.Plan.Lists[0] != (destinationList{Name: "Video", Enabled: true, Destinations: "example.net\n203.0.113.0/24"}) ||
		!reflect.DeepEqual(result.Plan.Profiles, plan.Profiles) {
		t.Fatalf("unexpected saved configuration: %+v", result)
	}
	compiled, err := run(context.Background(), []string{"compile-tunnel-policy", "--root", root}, nil)
	want := &tunnelPolicy{
		Revision: 1, Source: result.Plan.Source, Domains: []string{"example.net", "*.example.org"},
		IPv4: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}, IPv6: []netip.Prefix{netip.MustParsePrefix("2001:db8::1/128")},
	}
	if err != nil || compiled.State != "tunnel-policy-compiled" || !reflect.DeepEqual(compiled.Policy, want) {
		t.Fatalf("unexpected effective packet policy: %+v, %v", compiled.Policy, err)
	}

	if reply := call(panelRequest{Action: "save_tunnel_plan", Plan: &plan}); reply.Error != errTunnelConflict.Error() {
		t.Fatalf("stale revision accepted: %+v", reply)
	}
	update := *result.Plan
	update.Lists = []destinationList{{Name: "catch all", Enabled: true, Destinations: "0.0.0.0/0"}}
	if reply := call(panelRequest{Action: "save_tunnel_plan", Plan: &update}); reply.Error != errTunnelSettings.Error() {
		t.Fatalf("default route accepted: %+v", reply)
	}
	read := call(panelRequest{Action: "tunnel_plan"}).Plan
	if !reflect.DeepEqual(read, result.Plan) {
		t.Fatal("rejected update modified the saved plan")
	}
	unchanged, err := os.ReadFile(subscription)
	if err != nil || !bytes.Equal(unchanged, original) {
		t.Fatal("tunnel configuration modified settings of the subscription")
	}
	if reply := call(panelRequest{Action: "remove", ID: "fixture-provider"}); reply.Error != "" {
		t.Fatal(reply.Error)
	}
	read = call(panelRequest{Action: "tunnel_plan"}).Plan
	if !reflect.DeepEqual(read, result.Plan) {
		t.Fatal("subscription removal silently cleared the configured selection")
	}
	if reply := call(panelRequest{Action: "save_tunnel_plan", Plan: read}); reply.Error != errTunnelProfile.Error() {
		t.Fatalf("unavailable profiles accepted on edit: %+v", reply)
	}
}
