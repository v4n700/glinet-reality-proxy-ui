package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func privateStoreDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPanelSubscriptionLifecycle(t *testing.T) {
	const profileUUID = "11111111-2222-4333-8444-555555555555"
	root := privateStoreDir(t)
	s := store{
		root: root, requireRoot: true, now: time.Now,
		get: func(_ context.Context, address string) ([]byte, error) {
			if address != sourceFixture {
				t.Fatal("configured source was not preserved")
			}
			return []byte(fixtureLink(443, "Finland")), nil
		},
	}
	call := func(request string) panelReply {
		t.Helper()
		result := runPanel(context.Background(), s, strings.NewReader(request))
		encoded, err := json.Marshal(result)
		if err != nil || strings.Contains(string(encoded), sourceFixture) || strings.Contains(string(encoded), profileUUID) {
			t.Fatal("panel response disclosed credentials")
		}
		return result
	}
	config := `{"action":"configure","new":true,"id":"fixture-provider","intervalHours":6,"source":"` + sourceFixture + `","priority":["FI","SE"]}`
	if reply := call(config); reply.Error != "" || reply.Update.State != "configured" {
		t.Fatalf("configure failed: %+v", reply)
	}
	if reply := call(config); reply.Error != errExists.Error() {
		t.Fatalf("duplicate subscription was accepted: %+v", reply)
	}
	if reply := call(`{"action":"set_enabled","id":"fixture-provider","enabled":false}`); reply.Error != "" || reply.Update.Enabled {
		t.Fatalf("pause failed: %+v", reply)
	}
	if reply := call(`{"action":"configure","id":"fixture-provider","intervalHours":3,"nameFilter":"Finland","priority":["SE","FI"]}`); reply.Error != "" || reply.Update.Enabled {
		t.Fatalf("edit reset paused state: %+v", reply)
	}
	if reply := call(`{"action":"list"}`); reply.Error != "" || len(reply.Entries) != 1 || reply.Entries[0].NameFilter != "Finland" {
		t.Fatalf("list failed: %+v", reply)
	}
	if reply := call(`{"action":"set_enabled","id":"fixture-provider","enabled":true}`); reply.Error != "" || !reply.Update.Enabled {
		t.Fatalf("enable failed: %+v", reply)
	}
	if reply := call(`{"action":"refresh","id":"fixture-provider"}`); reply.Error != "" || reply.Update.Active != 1 {
		t.Fatalf("refresh failed: %+v", reply)
	}
	if reply := call(`{"action":"profiles","id":"fixture-provider","offset":0}`); reply.Error != "" || reply.Profiles.Total != 1 ||
		reply.Profiles.Nodes[0].Name != "Finland" || reply.Profiles.Nodes[0].Country != "FI" {
		t.Fatalf("profiles failed: %+v", reply)
	}
	if reply := call(`{"action":"remove","id":"fixture-provider"}`); reply.Error != "" || reply.Update.State != "removed" {
		t.Fatalf("remove failed: %+v", reply)
	}
	if _, err := os.Stat(filepath.Join(root, "fixture-provider")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed subscription still has state: %v", err)
	}
	if reply := call(config); reply.Error != "" || reply.Update.Active != 0 || reply.Update.Previous != 0 {
		t.Fatalf("recreated subscription inherited removed data: %+v", reply)
	}
}

func TestPanelRejectsInvalidRequestsAndUsesProvisionedRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	s := store{root: root, requireRoot: true, now: time.Now}
	ctx := context.Background()
	for _, invalid := range []string{
		`{"action":"list","root":"/etc"}`,
		`{"action":"list"} {"action":"list"}`,
		`{"action":"remove","id":"../firewall"}`,
		`{"action":"set_enabled","id":"fixture-provider"}`,
		`{"action":"profiles","id":"fixture-provider","offset":-1}`,
		`{"action":"execute","id":"fixture-provider"}`,
	} {
		if reply := runPanel(ctx, s, strings.NewReader(invalid)); reply.Error != errSettings.Error() {
			t.Fatalf("request should fail validation: %+v", reply)
		}
	}
	configure := `{"action":"configure","new":true,"id":"fixture-provider","intervalHours":6,"source":"` + sourceFixture + `"}`
	if reply := runPanel(ctx, s, strings.NewReader(configure)); reply.Error != errMissing.Error() {
		t.Fatalf("the panel used an unprovisioned root: %+v", reply)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("panel created an unprovisioned root: %v", err)
	}
}

func TestSchedulerStartsImmediatelyAndStopsOnCancellation(t *testing.T) {
	entered, done := make(chan struct{}), make(chan struct{})
	s := store{root: privateStoreDir(t), requireRoot: true, now: time.Now,
		get: func(ctx context.Context, _ string) ([]byte, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
	if _, err := s.configure("fixture-provider", fixtureSettings()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { s.schedule(ctx); close(done) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not run at startup")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not stop")
	}
	if state, err := s.status("fixture-provider"); err != nil || state.Failures != 0 || !state.NextAttempt.IsZero() {
		t.Fatalf("cancelled refresh was recorded as a failure: %+v %v", state, err)
	}
}
