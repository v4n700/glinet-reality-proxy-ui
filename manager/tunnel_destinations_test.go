package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
)

func TestPrimaryUsesHighestPriorityList(t *testing.T) {
	const first = `{"to":{"type":"domain","domain_list":"first.example.net"}}`
	const second = `{"to":{"type":"domain","domain_list":"second.example.net"}}`
	for _, data := range []string{
		`{"tunnels":[` + first + `,` + second + `]}`,
		`{"result":{"tunnels":[` + first + `,` + second + `]}}`,
	} {
		if got, err := decodePrimaryDestinations([]byte(data)); err != nil || got != "first.example.net" {
			t.Fatalf("unexpected primary destination: %q, %v", got, err)
		}
	}
	for _, data := range []string{
		`{"tunnels":[{"to":{"type":"exclude_domain","domain_list":"excluded.example.net"}},` + second + `]}`,
		`{"tunnels":[{"to":{"type":"domain"}},` + second + `]}`, `{"tunnels":[]}`,
	} {
		if _, err := decodePrimaryDestinations([]byte(data)); !errors.Is(err, errPrimaryDestinations) {
			t.Fatalf("used another or incompatible tunnel: %v", err)
		}
	}
}

func TestTunnelDestinationModesKeepManualListAndURLCache(t *testing.T) {
	ctx := context.Background()
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	const address = "https://destinations.example/list.txt?key=fixture"
	plan, err := s.loadTunnelPlan()
	if err != nil {
		t.Fatal(err)
	}
	previous := append([]destinationList(nil), plan.Lists...)
	response := "Fresh.Example.net\n203.0.113.0/24\nfresh.example.net"
	s.get = func(_ context.Context, source string) ([]byte, error) {
		if source != address {
			t.Fatalf("unexpected source %q", source)
		}
		return []byte(response), nil
	}
	plan.DestinationMode = "url"
	if _, err := s.saveTunnelPlan(ctx, plan, "http://unsafe.example/list", ""); !errors.Is(err, errSource) {
		t.Fatalf("invalid URL accepted: %v", err)
	}
	plan, err = s.saveTunnelPlan(ctx, plan, address, "")
	if err != nil || !plan.URLConfigured || !reflect.DeepEqual(plan.Lists, previous) {
		t.Fatalf("manual list or stored URL lost: %v", err)
	}
	wire, err := json.Marshal(plan)
	if err != nil || strings.Contains(string(wire), address) {
		t.Fatal("the panel exposed the destination URL")
	}
	primary := "old-primary.example.net"
	s.primaryList = func(context.Context) (string, error) { return primary, nil }
	plan.DestinationMode = "primary"
	plan, err = s.saveTunnelPlan(ctx, plan, "", "")
	if err != nil {
		t.Fatal(err)
	}
	primary = "current-primary.example.net"
	if lists, err := s.effectiveDestinationLists(ctx, plan); err != nil || lists[0].Destinations != primary {
		t.Fatalf("primary did not use the current list: %+v, %v", lists, err)
	}
	primary = ""
	if _, err := s.effectiveDestinationLists(ctx, plan); !errors.Is(err, errPrimaryDestinations) {
		t.Fatalf("an unavailable primary list did not fail closed: %v", err)
	}
	plan.AllTargets = true
	plan, err = s.saveTunnelPlan(ctx, plan, "", "")
	if err != nil || !reflect.DeepEqual(plan.Lists, previous) {
		t.Fatalf("all targets changed the manual list: %v", err)
	}
	policy := compileTunnelPolicy(plan)
	if !policy.AllTargets || len(policy.Domains)+len(policy.IPv4)+len(policy.IPv6) != 0 {
		t.Fatal("full mode included the saved selective list")
	}
	work := t.TempDir()
	if err := writePolicyInputs(work, policy, nil); err != nil {
		t.Fatal(err)
	}
	if mode, err := os.ReadFile(filepath.Join(work, "target-mode")); err != nil || string(mode) != "all\n" {
		t.Fatalf("full mode did not reach the lease worker: %q, %v", mode, err)
	}
}

func TestDestinationURLRequiresReviewOfTheSavedSnapshot(t *testing.T) {
	ctx := context.Background()
	s := savedCheckPlan(t, fixtureLink(443, "Finland")+"\n"+fixtureLink(8443, "Sweden"))
	const address = "https://destinations.example/list.txt?key=fixture"
	const original = "keep.example\nremove.example\n203.0.113.0/24"
	const revised = "keep.example\nadd.example\n203.0.113.0/25"
	response := original
	s.get = func(context.Context, string) ([]byte, error) { return []byte(response), nil }
	plan, err := s.loadTunnelPlan()
	if err != nil {
		t.Fatal(err)
	}
	plan.DestinationMode = "url"
	plan, err = s.saveTunnelPlan(ctx, plan, address, "")
	if err != nil {
		t.Fatal(err)
	}
	request := func(value panelRequest) panelReply {
		t.Helper()
		wire, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return runPanel(ctx, s, bytes.NewReader(wire))
	}
	assertSaved := func(want string, revision uint32) {
		t.Helper()
		current, err := s.loadTunnelPlan()
		if err != nil || current.Revision != revision || current.urlDestinations != want || current.destinationURL != address {
			t.Fatalf("unexpected saved destination list: revision %d, list %q, err %v", current.Revision, current.urlDestinations, err)
		}
	}

	response = revised
	preview := request(panelRequest{Action: "check_destination_url"})
	review := preview.DestinationReview
	if preview.Error != "" || preview.Destinations != 3 || review == nil ||
		!reflect.DeepEqual(review.Added, []string{"add.example", "203.0.113.0/25"}) ||
		!reflect.DeepEqual(review.Removed, []string{"remove.example", "203.0.113.0/24"}) {
		t.Fatalf("unexpected changes: %+v, %+v", preview, review)
	}
	assertSaved(original, plan.Revision)
	save := panelRequest{Action: "save_tunnel_plan", Plan: &plan, Source: address}
	if reply := request(save); reply.Error != errDestinationReview.Error() {
		t.Fatalf("accepted replacement without review: %+v", reply)
	}
	save.DestinationSnapshot = review.Snapshot
	save.Source = "https://another.example/list.txt"
	if reply := request(save); reply.Error != errDestinationReview.Error() {
		t.Fatalf("accepted review from another source: %+v", reply)
	}
	save.Source = ""
	response = "missing-fields.example"
	if reply := request(save); reply.Error != errDestinationReview.Error() {
		t.Fatalf("accepted unreviewed valid change: %+v", reply)
	}
	response = ""
	if reply := request(save); reply.Error != errDestinationList.Error() {
		t.Fatalf("accepted invalid replacement: %+v", reply)
	}
	assertSaved(original, plan.Revision)

	response = revised
	reply := request(save)
	if reply.Error != "" || reply.Plan == nil {
		t.Fatalf("reviewed change failed to save: %+v", reply)
	}
	assertSaved(revised, plan.Revision+1)
	save.Plan = reply.Plan
	if reply := request(save); reply.Error != errDestinationReview.Error() {
		t.Fatalf("reused a snapshot review against another revision: %+v", reply)
	}
	assertSaved(revised, plan.Revision+1)

	s.get = func(context.Context, string) ([]byte, error) {
		t.Error("starting REALITY fetched an unapproved list")
		return []byte("unreviewed.example"), nil
	}
	for _, killSwitch := range []bool{false, true} {
		if err := s.saveKillSwitch(killSwitch); err != nil {
			t.Fatal(err)
		}
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.tunnel = newTunnelRuntime(ctx, func(ctx context.Context, policy tunnelPolicy, _ profile, report func(string)) error {
				if policy.AllowFallback == killSwitch ||
					!reflect.DeepEqual(policy.Domains, []string{"keep.example", "add.example"}) ||
					len(policy.IPv4) != 1 || policy.IPv4[0].String() != "203.0.113.0/25" {
					t.Errorf("started with a different policy: %+v", policy)
				}
				report("connected")
				<-ctx.Done()
				return ctx.Err()
			})
			if err := s.tunnel.start(s, plan.Revision+1); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if state := s.tunnel.status(); state.State != "connected" {
				t.Fatalf("unexpected connection state: %+v", state)
			}
			s.tunnel.close()
		})
	}
}
