package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func guardDNSWork(state savedTunnelGuard) string {
	return filepath.Join(packagedRuntimeRoot, "domain-dns-"+state.ID)
}

func callGuardDNS(ctx context.Context, state savedTunnelGuard, action string) error {
	if ctx.Err() != nil {
		return errTunnelClassifierFailed
	}
	// Let each audited journal operation finish before Stop can undo it.
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(check, "/bin/sh", "-ec",
		`export PATH=/usr/sbin:/usr/bin:/sbin:/bin; . "$1"; shift; lan_guard_dns "$@"`, "guard-dns",
		filepath.Join(routingDir, "lan-policy.sh"), action, guardDNSWork(state),
		state.LAN, state.DNS.Gateway.String(), strconv.Itoa(state.DNS.BasePort), state.ID, state.Subnet.String())
	if err := cmd.Run(); err != nil {
		return errTunnelClassifierFailed
	}
	return nil
}

func (g *packagedProtection) startDomainDNS(ctx context.Context, state savedTunnelGuard) error {
	work := guardDNSWork(state)
	if err := os.Mkdir(work, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) || checkPrivateDir(work) != nil {
			return errTunnelClassifierFailed
		}
		if err := callGuardDNS(ctx, state, "revert"); err != nil {
			return err
		}
	}
	policy := tunnelPolicy{Source: state.Source, Domains: state.DNS.Domains}
	if err := writePolicyLists(work, policy); err != nil {
		return errTunnelClassifierFailed
	}
	if err := os.WriteFile(filepath.Join(work, "domain-alias-pool"), []byte(domainAliasPool.String()+"\n"), 0600); err != nil {
		return errTunnelClassifierFailed
	}
	if err := callGuardDNS(ctx, state, "prepare"); err != nil {
		return err
	}
	lifetime, cancel := context.WithCancel(g.ctx)
	child, err := launchGuardDNS(ctx, lifetime, state)
	if err == nil {
		err = callGuardDNS(ctx, state, "apply")
	}
	done := make(chan struct{})
	g.dnsCancel, g.dnsDone = cancel, done
	go func() {
		defer close(done)
		keepGuardDNS(lifetime, state, child)
	}()
	return err
}

func launchGuardDNS(ctx, lifetime context.Context, state savedTunnelGuard) (chan struct{}, error) {
	runCtx, stop := context.WithCancel(lifetime)
	cmd := exec.CommandContext(runCtx, "/usr/sbin/dnsmasq", "--conf-file="+filepath.Join(guardDNSWork(state), "dnsmasq.conf"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		stop()
		return nil, errTunnelClassifierFailed
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		stop()
		close(done)
	}()
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	listeners := dnsListeners(state.DNS.Gateway.As4(), state.DNS.BasePort+3)
	if waitOwnedListeners(check, cmd.Process.Pid, listeners...) &&
		probeGuardDNS(check, state) == nil && ownsListeners(cmd.Process.Pid, listeners...) {
		return done, nil
	}
	stop()
	<-done
	return nil, errTunnelClassifierFailed
}

func probeGuardDNS(ctx context.Context, state savedTunnelGuard) error {
	address := net.JoinHostPort(state.DNS.Gateway.String(), strconv.Itoa(state.DNS.BasePort+3))
	reply, err := queryDNSAt(ctx, "tcp4", address, "health."+state.ID+".invalid", dnsmessage.TypeA)
	if err == nil && reply.RCode == dnsmessage.RCodeSuccess && len(reply.Answers) == 1 {
		if answer, ok := reply.Answers[0].Body.(*dnsmessage.AResource); ok && answer.A == [4]byte{127, 0, 0, 1} {
			return nil
		}
	}
	return errTunnelClassifierFailed
}

func keepGuardDNS(ctx context.Context, state savedTunnelGuard, child chan struct{}) {
	ticker := time.NewTicker(leaseRenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if child != nil {
				<-child
			}
			return
		case <-child:
			child = nil
			_ = callGuardDNS(ctx, state, "revert")
		case <-ticker.C:
			if child == nil {
				if callGuardDNS(ctx, state, "revert") != nil || callGuardDNS(ctx, state, "prepare") != nil {
					continue
				}
				child, _ = launchGuardDNS(ctx, ctx, state)
				if child != nil {
					_ = callGuardDNS(ctx, state, "apply")
				}
				continue
			}
			if callGuardDNS(ctx, state, "check") != nil &&
				callGuardDNS(ctx, state, "revert") == nil &&
				callGuardDNS(ctx, state, "prepare") == nil {
				_ = callGuardDNS(ctx, state, "apply")
			}
		}
	}
}

func (g *packagedProtection) releaseDomainDNS(state savedTunnelGuard) error {
	if g.dnsCancel != nil {
		g.dnsCancel()
		<-g.dnsDone
		g.dnsCancel, g.dnsDone = nil, nil
	}
	work := guardDNSWork(state)
	if err := checkPrivateDir(work); errors.Is(err, errMissing) {
		return nil
	} else if err != nil {
		return errTunnelProtectionFailed
	}
	if err := callGuardDNS(context.Background(), state, "revert"); err != nil {
		return errTunnelProtectionFailed
	}
	if err := os.RemoveAll(work); err != nil {
		return errTunnelProtectionFailed
	}
	return nil
}
