package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const packagedStateRoot = "/etc/glinet-reality"
const packagedRuntimeRoot = "/var/run/glinet-reality"

type packagedProtection struct {
	root           string
	ctx            context.Context
	dnsCancel      context.CancelFunc
	dnsDone        chan struct{}
	firewallCancel context.CancelFunc
	firewallDone   chan struct{}
}

func (g packagedProtection) path() string {
	return filepath.Join(g.root, tunnelGuardFile)
}

func (g packagedProtection) lock() (*flock.Flock, error) {
	if checkPrivateDir(g.root) != nil {
		return nil, errTunnelProtectionFailed
	}
	lock := flock.New(g.path()+".lock", flock.SetPermissions(0600))
	if acquired, err := lock.TryLock(); err != nil || !acquired {
		return nil, errTunnelProtectionFailed
	}
	return lock, nil
}

func (g packagedProtection) load() (savedTunnelGuard, error) {
	var state savedTunnelGuard
	if err := readJSON(g.path(), &state); errors.Is(err, os.ErrNotExist) {
		return state, nil
	} else if err != nil || !state.valid() {
		return state, errTunnelProtectionFailed
	}
	return state, nil
}

func (g *packagedProtection) arm(ctx context.Context, policy *tunnelPolicy) (bool, error) {
	network, err := readPreviewNetwork(ctx)
	if err != nil {
		return false, err
	}
	if err := checkDomainAliasRoutes(ctx, *policy); err != nil {
		return false, err
	}
	lock, err := g.lock()
	if err != nil {
		return false, err
	}
	defer lock.Unlock()
	state, err := g.load()
	if err != nil {
		return true, err
	}
	if state.Revision != 0 {
		return true, errTunnelProtectionFailed
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return false, errTunnelProtectionFailed
	}
	subnet, _ := netip.ParsePrefix(network.subnet)
	state = savedTunnelGuard{ID: hex.EncodeToString(id[:]), Revision: policy.Revision,
		LAN: network.bridge, Subnet: subnet.Masked(), Source: policy.Source, AllTargets: policy.AllTargets,
		DomainDNS: len(policy.Domains) != 0, IPv4: policy.IPv4, IPv6: policy.IPv6}
	if state.DomainDNS {
		base, err := previewPorts()
		if err != nil {
			return false, err
		}
		gateway, _ := netip.ParseAddr(network.gateway)
		state.DNS = &savedGuardDNS{Gateway: gateway, BasePort: base, Domains: policy.Domains}
	}
	if !state.valid() || writeJSON(g.path(), state) != nil {
		// writeJSON may have renamed the file before reporting a directory sync error.
		_, err := os.Lstat(g.path())
		return !errors.Is(err, os.ErrNotExist), errTunnelProtectionFailed
	}
	if err := g.installFirewall(ctx, state); err != nil {
		return true, err
	}
	if state.DNS != nil {
		if err := g.startDomainDNS(ctx, state); err != nil {
			return true, err
		}
		policy.guardDNSBase = state.DNS.BasePort
	}
	policy.protectedLAN, policy.protectedNet, policy.protectedGateway = network.bridge, network.subnet, network.gateway
	return true, nil
}

func (g *packagedProtection) restore() (uint32, error) {
	if _, err := os.Lstat(g.path()); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	lock, err := g.lock()
	if err != nil {
		return 0, err
	}
	defer lock.Unlock()
	state, err := g.load()
	if err != nil || state.Revision == 0 {
		return 0, err
	}
	if err := g.installFirewall(context.Background(), state); err != nil {
		return state.Revision, err
	}
	if g.ctx != nil && state.DNS != nil {
		return state.Revision, g.startDomainDNS(g.ctx, state)
	}
	return state.Revision, nil
}

func (g *packagedProtection) release() error {
	if _, err := os.Lstat(g.path()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	lock, err := g.lock()
	if err != nil {
		return err
	}
	defer lock.Unlock()
	state, err := g.load()
	if err != nil || state.Revision == 0 {
		return err
	}
	if err := checkPreviewMarker(filepath.Join(packagedRuntimeRoot, "active-lease")); err != nil {
		return err
	}
	if state.DNS != nil {
		if err := g.releaseDomainDNS(state); err != nil {
			return err
		}
	}
	if err := runGuardRules(context.Background(), state.rules(true)); err != nil {
		return err
	}
	if err := os.Remove(g.path()); err != nil {
		// Preserve the guard when Stop could not commit the removal of its intent.
		_ = runGuardRules(context.Background(), state.rules(false))
		return errTunnelProtectionFailed
	}
	if g.firewallCancel != nil {
		g.firewallCancel()
		<-g.firewallDone
		g.firewallCancel, g.firewallDone = nil, nil
	}
	return nil
}

func (g *packagedProtection) installFirewall(ctx context.Context, state savedTunnelGuard) error {
	err := runGuardRules(ctx, state.rules(false))
	if g.ctx == nil {
		return err
	}
	var expected []byte
	if err == nil {
		expected, err = guardFirewallSnapshot(ctx, state)
	}
	lifetime, cancel := context.WithCancel(g.ctx)
	done := make(chan struct{})
	g.firewallCancel, g.firewallDone = cancel, done
	go func() {
		defer close(done)
		g.keepFirewall(lifetime, state, expected)
	}()
	return err
}

func guardFirewallSnapshot(ctx context.Context, state savedTunnelGuard) ([]byte, error) {
	check, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(check, "/usr/sbin/nft", "-n", "list", "table", "inet", "glinet_reality_"+state.ID)
	output, err := cmd.Output()
	if err != nil || len(output) == 0 {
		return nil, errTunnelProtectionFailed
	}
	return output, nil
}

func (g *packagedProtection) keepFirewall(ctx context.Context, state savedTunnelGuard, expected []byte) {
	ticker := time.NewTicker(leaseRenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			current, err := guardFirewallSnapshot(ctx, state)
			if err == nil && bytes.Equal(current, expected) {
				continue
			}
			lock, err := g.lock()
			if err != nil {
				continue
			}
			saved, err := g.load()
			if err == nil && saved.ID != state.ID {
				_ = lock.Unlock()
				return
			}
			if err == nil && runGuardRules(ctx, state.rules(false)) == nil && expected == nil {
				expected, _ = guardFirewallSnapshot(ctx, state)
			}
			_ = lock.Unlock()
		}
	}
}

func runGuardRules(ctx context.Context, rules string) error {
	// Flint 2 accepts a ruleset file but its packaged nft rejects -f -.
	file, err := os.CreateTemp("", "glinet-reality-*.nft")
	if err != nil {
		return errTunnelProtectionFailed
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(rules)
	if err := file.Close(); writeErr != nil || err != nil {
		return errTunnelProtectionFailed
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/nft", "-f", file.Name())
	if err := cmd.Run(); err != nil {
		return errTunnelProtectionFailed
	}
	return nil
}

func runProtectionCommand(args []string) (bool, error) {
	if len(args) == 0 || (args[0] != "restore-protection" && args[0] != "release-protection") {
		return false, nil
	}
	if len(args) != 1 || os.Geteuid() != 0 {
		return true, errSettings
	}
	guard := packagedProtection{root: packagedStateRoot}
	if args[0] == "release-protection" {
		return true, guard.release()
	}
	_, err := guard.restore()
	return true, err
}
