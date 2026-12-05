package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sourceFixture = "https://subscriptions.example/subscription/fixture-only"

func fixtureLink(port int, label string) string {
	key := base64.RawURLEncoding.EncodeToString([]byte("12345678901234567890123456789012"))
	return fmt.Sprintf("vless://11111111-2222-4333-8444-555555555555@fixture.example:%d?security=reality&type=tcp&flow=xtls-rprx-vision&pbk=%s&sid=0123&fp=firefox#%s",
		port, key, url.QueryEscape(label))
}

func fixtureSettings() settings {
	return settings{Version: stateVersion, Source: sourceFixture, Enabled: true, IntervalHours: 6, Priorities: []string{"FI", "SE"}}
}

func TestImportUsesPassWall2(t *testing.T) {
	config := fixtureSettings()
	fi := fixtureLink(443, "Finland")
	se := fixtureLink(444, "Stockholm")
	insecure := strings.Replace(fixtureLink(445, "Finland"), "security=reality", "security=reality&allowInsecure=1", 1)
	list := strings.Join([]string{se, fi, fi, insecure, "trojan://ignored.example"}, "\n")
	result, err := importFeed(context.Background(), []byte(base64.StdEncoding.EncodeToString([]byte(list))), config)
	if err != nil || result.received != 5 || result.rejected != 1 || len(result.profiles) != 2 {
		t.Fatalf("unexpected import count or error: %v", err)
	}
	if p := result.profiles[0]; p.Country != "FI" || p.Host != "fixture.example" || p.Port != 443 ||
		p.Fingerprint != "firefox" || p.SNI != "fixture.example" || p.Flow != "xtls-rprx-vision" || p.ShortID != "0123" {
		t.Fatal("PassWall2 fields were not preserved")
	}
	config.Exclude = []string{result.profiles[0].ID}
	result, err = importFeed(context.Background(), []byte(list), config)
	if err != nil || len(result.profiles) != 1 || result.profiles[0].Country != "SE" {
		t.Fatal("the profile allowlist and exclusion were not applied")
	}
	config.Countries = []string{"SE"}
	config.NameFilter = "^Helsinki$"
	if _, err := importFeed(context.Background(), []byte(list), config); !errors.Is(err, errEmpty) {
		t.Fatalf("unexpected restrictive filter result: %v", err)
	}
}

func TestRefreshPreservesAndRollsBackSnapshots(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	response := fixtureLink(443, "Finland")
	var fetchError error
	calls := 0
	s := store{root: root, now: func() time.Time { return now }, get: func(context.Context, string) ([]byte, error) {
		calls++
		return []byte(response), fetchError
	}}
	if _, err := s.configure("fixture-provider", fixtureSettings()); err != nil {
		t.Fatalf("create settings: %v", err)
	}
	ctx := context.Background()
	if status, err := s.refresh(ctx, "fixture-provider", false); err != nil || status.Active != 1 || status.State != "updated" {
		t.Fatalf("first refresh: %+v %v", status, err)
	}
	path := filepath.Join(root, "fixture-provider", "snapshots.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := s.refresh(ctx, "fixture-provider", true); err != nil || status.State != "deferred" || calls != 1 {
		t.Fatalf("rate limit: %+v %v", status, err)
	}
	now = now.Add(6 * time.Hour)
	if status, err := s.refresh(ctx, "fixture-provider", false); err != nil || status.State != "unchanged" {
		t.Fatalf("identical feed: %+v %v", status, err)
	}
	if after, err := os.Stat(path); err != nil || after.ModTime() != info.ModTime() {
		t.Fatal("identical feed rewrote the snapshot")
	}
	now = now.Add(6 * time.Hour)
	response = "proxies:\n  - unsupported fixture"
	if status, err := s.refresh(ctx, "fixture-provider", false); !errors.Is(err, errFeed) || status.Active != 1 || status.Failures != 1 ||
		!status.NextAttempt.Equal(now.Add(time.Minute)) {
		t.Fatalf("unsupported feed: %+v %v", status, err)
	}
	now = now.Add(time.Minute)
	fetchError = errTLS
	if status, err := s.refresh(ctx, "fixture-provider", false); !errors.Is(err, errTLS) || status.Active != 1 || status.Failures != 2 ||
		!status.NextAttempt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("fetch failure: %+v %v", status, err)
	}
	now = now.Add(2 * time.Minute)
	fetchError = nil
	response = strings.Join([]string{fixtureLink(444, "Sweden"), fixtureLink(445, "Finland")}, "\n")
	if status, err := s.refresh(ctx, "fixture-provider", false); err != nil || status.State != "updated" || status.Active != 2 || status.Previous != 1 || status.Failures != 0 {
		t.Fatalf("replacement: %+v %v", status, err)
	}
	if status, err := s.rollback("fixture-provider"); err != nil || status.Active != 1 || status.Previous != 2 {
		t.Fatalf("rollback: %+v %v", status, err)
	}
	if _, err := s.setEnabled("fixture-provider", false); err != nil {
		t.Fatal(err)
	}
	before := calls
	if status, err := s.refresh(ctx, "fixture-provider", true); err != nil || status.State != "disabled" || calls != before {
		t.Fatalf("disable: %+v %v", status, err)
	}
}

func TestConcurrentRefreshIsRejected(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := store{root: filepath.Join(t.TempDir(), "state"), now: time.Now, get: func(context.Context, string) ([]byte, error) {
		close(entered)
		<-release
		return []byte(fixtureLink(443, "Finland")), nil
	}}
	if _, err := s.configure("fixture-provider", fixtureSettings()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.refresh(context.Background(), "fixture-provider", true); done <- err }()
	<-entered
	_, collision := s.refresh(context.Background(), "fixture-provider", true)
	close(release)
	if err := <-done; err != nil || !errors.Is(collision, errBusy) {
		t.Fatalf("expected one successful fetch and one active lock, got %v and %v", err, collision)
	}
}

func TestScheduledRefreshIsolatesSubscriptions(t *testing.T) {
	const brokenSource = "https://subscriptions.example/subscription/broken-fixture"
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	calls := 0
	s := store{root: filepath.Join(t.TempDir(), "state"), now: func() time.Time { return now },
		get: func(_ context.Context, source string) ([]byte, error) {
			calls++
			if source == brokenSource {
				return nil, errTLS
			}
			return []byte(fixtureLink(443, "Finland")), nil
		}}
	config := fixtureSettings()
	config.Source = brokenSource
	if _, err := s.configure("broken", config); err != nil {
		t.Fatal(err)
	}
	config = fixtureSettings()
	if _, err := s.configure("healthy", config); err != nil {
		t.Fatal(err)
	}
	config.Enabled = false
	if _, err := s.configure("paused", config); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	batch, err := s.refreshDue(ctx)
	if !errors.Is(err, errTLS) || len(batch.Subscriptions) != 3 || calls != 2 ||
		batch.Subscriptions[0].Error != errTLS.Error() || batch.Subscriptions[1].State != "updated" || batch.Subscriptions[2].State != "disabled" {
		t.Fatalf("independent refresh: %+v %v", batch, err)
	}
	now = now.Add(time.Second)
	batch, err = s.refreshDue(ctx)
	if err != nil || len(batch.Subscriptions) != 3 || calls != 2 ||
		batch.Subscriptions[0].State != "deferred" || batch.Subscriptions[1].State != "deferred" {
		t.Fatalf("scheduled backoff: %+v %v", batch, err)
	}
}

func TestHTTPSVerificationRedirectAndBounds(t *testing.T) {
	for _, invalid := range []string{
		"http://provider.example/path", "https://u@provider.example/token", "https://provider.example:443/path",
		"https://127.0.0.1/token", "https://router.local/token", "https://host.localhost/token", "https://*.example.com/path",
	} {
		if _, err := sourceURL(invalid); !errors.Is(err, errSource) {
			t.Fatalf("accepted a disallowed source: %s", invalid)
		}
	}
	for _, valid := range []string{"https://provider.example/feed?key=fixture", "https://subscription.example/profiles"} {
		if _, err := sourceURL(valid); err != nil {
			t.Fatalf("rejected a valid subscription URL: %v", err)
		}
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/valid", http.StatusTemporaryRedirect)
		case "/oversize":
			_, _ = w.Write([]byte(strings.Repeat("x", maxFeed+1)))
		default:
			_, _ = fmt.Fprint(w, fixtureLink(443, "Finland"))
		}
	}))
	defer server.Close()
	ctx := context.Background()
	u, _ := url.Parse(server.URL)
	if _, err := downloadFeed(ctx, feedClient(), u); !errors.Is(err, errSource) {
		t.Fatalf("allowed a connection to the local fixture: %v", err)
	}
	fixtureClient := func() *http.Client {
		client := feedClient()
		// Use the local fixture dialer to exercise TLS and HTTP independently of the address check.
		client.Transport.(*http.Transport).DialContext = (&net.Dialer{}).DialContext
		return client
	}
	if _, err := downloadFeed(ctx, fixtureClient(), u); !errors.Is(err, errTLS) {
		t.Fatalf("untrusted certificate was accepted: %v", err)
	}
	client := fixtureClient()
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12,
		RootCAs: server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	if _, err := downloadFeed(ctx, client, u); err != nil {
		t.Fatalf("trusted certificate was rejected: %v", err)
	}
	u.Path = "/redirect"
	if _, err := downloadFeed(ctx, client, u); !errors.Is(err, errHTTP) {
		t.Fatalf("the redirect was followed: %v", err)
	}
	u.Path = "/oversize"
	if _, err := downloadFeed(ctx, client, u); !errors.Is(err, errLarge) {
		t.Fatalf("the size limit failed: %v", err)
	}
}

func TestFeedConnectionRejectsNonPublicAddresses(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.1", "169.254.1.1", "192.0.2.1", "::1", "::ffff:10.0.0.1", "fd00::1", "64:ff9b::a00:1", "2001:db8::1"} {
		if publicRemoteAddress(netip.MustParseAddr(address)) {
			t.Fatalf("accepted non-public %s", address)
		}
		if conn, err := dialFeed(context.Background(), "tcp", net.JoinHostPort(address, "443")); !errors.Is(err, errSource) {
			if conn != nil {
				_ = conn.Close()
			}
			t.Errorf("dial did not reject %s: %v", address, err)
		}
	}
	for _, address := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !publicRemoteAddress(netip.MustParseAddr(address)) {
			t.Errorf("rejected public %s", address)
		}
	}
}
