package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"flint-reality/subscriptions/dohrelay"
)

const (
	routingDir           = "/usr/libexec/glinet-reality"
	leaseLifetimeSeconds = 120
	leaseRenewInterval   = 20 * time.Second
)

type previewNetwork struct {
	bridge, subnet, gateway, wan string
}

func attachPackagedTunnel(ctx context.Context, s *store, socket string) {
	if socket != filepath.Join(packagedRuntimeRoot, "admin-panel.sock") || s.root != packagedStateRoot {
		return
	}
	runtime := newTunnelRuntime(ctx, packagedTunnelDriver(filepath.Dir(socket)))
	guard := &packagedProtection{root: s.root, ctx: ctx}
	runtime.protection = guard
	revision, err := guard.restore()
	if revision != 0 || err != nil {
		enabled := true
		runtime.state = tunnelRunState{State: "blocked", Revision: revision, KillSwitch: &enabled,
			Error: errTunnelInterrupted.Error(), ProtectionHeld: true}
		if err != nil {
			runtime.state.State, runtime.state.Error = "error", publicError(err)
		}
	}
	s.tunnel = runtime
}

func readPreviewNetwork(ctx context.Context) (previewNetwork, error) {
	check, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	output, err := exec.CommandContext(check, "/bin/sh", filepath.Join(routingDir, "preflight.sh")).Output()
	if err != nil {
		switch strings.TrimSpace(string(output)) {
		case errStockVPNActive.Error():
			return previewNetwork{}, errStockVPNActive
		case errStockVPNUnknown.Error():
			return previewNetwork{}, errStockVPNUnknown
		default:
			return previewNetwork{}, errTunnelNetworkUnsupported
		}
	}
	fields := strings.Fields(string(output))
	if len(fields) != 4 {
		return previewNetwork{}, errTunnelNetworkUnsupported
	}
	prefix, prefixErr := netip.ParsePrefix(fields[1])
	address, addrErr := netip.ParseAddr(fields[2])
	if prefixErr != nil || addrErr != nil || !address.Is4() || !prefix.Contains(address) {
		return previewNetwork{}, errTunnelNetworkUnsupported
	}
	return previewNetwork{fields[0], fields[1], fields[2], fields[3]}, nil
}

func checkDomainAliasRoutes(ctx context.Context, policy tunnelPolicy) error {
	if len(policy.Domains) == 0 {
		return nil
	}
	for _, prefix := range policy.IPv4 {
		if prefix.Overlaps(domainAliasPool) {
			return errTunnelNetworkUnsupported
		}
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	routes, err := exec.CommandContext(check, "ip", "-4", "route", "show", "table", "all").Output()
	if err != nil {
		return errTunnelNetworkUnsupported
	}
	for line := range strings.SplitSeq(string(routes), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "unicast", "local", "broadcast", "multicast", "anycast", "blackhole", "unreachable", "prohibit", "throw", "nat":
			fields = fields[1:]
		}
		if len(fields) != 0 {
			prefix := tunnelAddressPrefix(fields[0])
			if prefix.IsValid() && prefix.Bits() != 0 && prefix.Overlaps(domainAliasPool) {
				return errTunnelNetworkUnsupported
			}
		}
	}
	return nil
}

func previewPorts() (int, error) {
	for tries := 0; tries < 20; tries++ {
		var random [2]byte
		if _, err := rand.Read(random[:]); err != nil {
			return 0, err
		}
		base := previewPortMin + int(uint16(random[0])<<8|uint16(random[1]))%(previewPortMax-previewPortMin)
		var listeners []interface{ Close() error }
		const ports = 5
		for port := base; port < base+ports; port++ {
			address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
			tcp, err := net.Listen("tcp4", address)
			if err != nil {
				break
			}
			listeners = append(listeners, tcp)
			udp, err := net.ListenPacket("udp4", address)
			if err != nil {
				break
			}
			listeners = append(listeners, udp)
		}
		for _, listener := range listeners {
			_ = listener.Close()
		}
		if len(listeners) == 2*ports {
			return base, nil
		}
	}
	return 0, errTunnelNetworkUnsupported
}

func packagedTunnelDriver(runtime string) tunnelDriver {
	return func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) (runErr error) {
		network, err := readPreviewNetwork(ctx)
		if err != nil {
			return err
		}
		if policy.protectedLAN != "" && (network.bridge != policy.protectedLAN || network.subnet != policy.protectedNet ||
			network.gateway != policy.protectedGateway) {
			return errTunnelNetworkUnsupported
		}
		if err := checkDomainAliasRoutes(ctx, policy); err != nil {
			return err
		}
		marker := filepath.Join(runtime, "active-lease")
		if err := checkPreviewMarker(marker); err != nil {
			return err
		}
		var upstream previewResolver
		resolverData, err := os.ReadFile(filepath.Join(routingDir, "preview-dns.json"))
		if err != nil {
			return errTunnelNetworkUnsupported
		}
		if json.Unmarshal(resolverData, &upstream) != nil {
			return errTunnelNetworkUnsupported
		}
		resolverIP, err := netip.ParseAddr(upstream.Address)
		if err != nil || !resolverIP.IsGlobalUnicast() || resolverIP.IsPrivate() || upstream.Host == "" {
			return errTunnelNetworkUnsupported
		}
		port := policy.guardDNSBase
		if port == 0 {
			port, err = previewPorts()
			if err != nil {
				return errTunnelNetworkUnsupported
			}
		}
		endpoint, _, err := probeXrayEndpoint(ctx, packagedXray, node, network.wan, "status", true)
		if err != nil {
			if errors.Is(err, errXrayUnavailable) || errors.Is(err, errSocksUnavailable) ||
				errors.Is(err, errXrayEndpointDenied) || errors.Is(err, errXrayEndpointUnavailable) {
				return err
			}
			return errTunnelStartFailed
		}
		node.Host = endpoint.String()
		config, err := previewXrayConfig(ctx, node, network.wan, port, upstream, policy)
		if err != nil {
			return errXrayConfig
		}
		defer clear(config)
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = testXrayConfig(check, packagedXray, config)
		cancel()
		if err != nil {
			return err
		}
		work, token, err := initPreviewWorkspace(policy, config)
		if err != nil {
			return errTunnelWatchdogFailed
		}
		lease := previewLease{
			dir: work, args: []string{filepath.Join(work, "lease"), network.bridge, network.subnet,
				network.gateway, strconv.Itoa(port), strconv.Itoa(port + 3), token, strconv.Itoa(leaseLifetimeSeconds), "/usr/sbin/dnsmasq"},
		}
		if err := os.WriteFile(marker, []byte(work+"\n"), 0600); err != nil {
			_ = os.RemoveAll(work)
			return errTunnelWatchdogFailed
		}
		defer func() {
			if !lease.cleanup() {
				runErr = errTunnelCleanupFailed
				return
			}
			_ = os.RemoveAll(work)
			_ = os.Remove(marker)
		}()
		if err := lease.watch(); err != nil {
			return errTunnelWatchdogFailed
		}
		if err := lease.wait(ctx, "armed", 5*time.Second); err != nil {
			return errTunnelWatchdogFailed
		}
		if err := checkXrayEndpointRoute(ctx, endpoint, network.wan); err != nil {
			return err
		}
		xray := exec.Command(packagedXray, "run", "-c", filepath.Join(work, "xray.json"))
		xray.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		if err := xray.Start(); err != nil {
			return errXrayUnavailable
		}
		go func() { _ = xray.Wait() }()
		if err := os.WriteFile(filepath.Join(work, "lease", "xray.pid"), []byte(fmt.Sprintln(xray.Process.Pid)), 0600); err != nil {
			_ = xray.Process.Kill()
			return errTunnelWatchdogFailed
		}
		loopback := [4]byte{127, 0, 0, 1}
		xrayListeners := []localListener{{"tcp", loopback, port}, {"udp", loopback, port}, {"udp", loopback, port + 2}}
		if len(policy.Domains) != 0 {
			xrayListeners = append(xrayListeners, localListener{"tcp", loopback, port + 4}, localListener{"udp", loopback, port + 4})
		}
		if !waitOwnedListeners(ctx, xray.Process.Pid, xrayListeners...) {
			return errTunnelStartFailed
		}
		relay, err := dohrelay.Start(ctx, net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)), strconv.Itoa(port+2), upstream.Host)
		if err != nil {
			return errTunnelDNSRelayFailed
		}
		defer relay.Close()
		if err := probePreviewDNS(ctx, "udp4", port+1, upstream.Host, false); err != nil {
			return errTunnelDNSRelayFailed
		}
		current, err := readPreviewNetwork(ctx)
		if err != nil {
			return err
		}
		if current != network {
			return errTunnelNetworkUnsupported
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := lease.call(context.WithoutCancel(ctx), "prepare"); err != nil {
			return errTunnelPolicyPrepareFailed
		}
		var classifier *os.Process
		classifierListeners := dnsListeners(netip.MustParseAddr(network.gateway).As4(), port+3)
		if policy.guardDNSBase == 0 {
			classifier, err = startLeaseClassifier(work)
			if err != nil {
				return err
			}
			if !waitOwnedListeners(ctx, classifier.Pid, classifierListeners...) {
				return errTunnelClassifierFailed
			}
		}
		// Start only forks dnsmasq. Wait for a TCP answer before probing UDP,
		// which can fail immediately if dnsmasq has not bound the port yet.
		dnsHost := upstream.Host
		domainDNS := len(policy.Domains) != 0
		if domainDNS {
			dnsHost = policy.Domains[0]
			if suffix, wildcard := strings.CutPrefix(dnsHost, "*."); wildcard {
				dnsHost = "a." + suffix
			}
		}
		for _, protocol := range []string{"tcp4", "udp4"} {
			if err := probePreviewDNS(ctx, protocol, port+3, dnsHost, domainDNS); err != nil {
				return errTunnelClassifierFailed
			}
		}
		current, err = readPreviewNetwork(ctx)
		if err != nil {
			return err
		}
		if current != network {
			return errTunnelNetworkUnsupported
		}
		if err := checkDomainAliasRoutes(ctx, policy); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ownsListeners(xray.Process.Pid, xrayListeners...) {
			return errTunnelStartFailed
		}
		if classifier != nil && !ownsListeners(classifier.Pid, classifierListeners...) {
			return errTunnelClassifierFailed
		}
		if err := lease.call(context.WithoutCancel(ctx), "apply"); err != nil {
			return errTunnelPolicyApplyFailed
		}
		if err := lease.renew(ctx); err != nil {
			return err
		}
		report("connected")
		probe := func(ctx context.Context) error {
			if !ownsListeners(xray.Process.Pid, xrayListeners...) {
				return errTunnelInterrupted
			}
			if classifier != nil && !ownsListeners(classifier.Pid, classifierListeners...) {
				return errTunnelClassifierFailed
			}
			if err := checkXrayEndpointRoute(ctx, endpoint, network.wan); err != nil {
				return err
			}
			if err := probePreviewDNS(ctx, "udp4", port+1, upstream.Host, false); err != nil {
				return err
			}
			if policy.guardDNSBase != 0 {
				if err := probePreviewDNS(ctx, "udp4", port+3, dnsHost, true); err != nil {
					return errTunnelClassifierFailed
				}
			}
			return nil
		}
		return lease.follow(ctx, network, xray.Process, classifier, policy.AllowFallback, probe, report)
	}
}

func dnsListeners(gateway [4]byte, port int) []localListener {
	loopback := [4]byte{127, 0, 0, 1}
	return []localListener{{"tcp", gateway, port}, {"udp", gateway, port}, {"tcp", loopback, port}, {"udp", loopback, port}}
}

func startLeaseClassifier(work string) (*os.Process, error) {
	classifier := exec.Command("/usr/sbin/dnsmasq", "--conf-file="+filepath.Join(work, "lease", "dnsmasq.conf"))
	classifier.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := classifier.Start(); err != nil {
		return nil, errTunnelClassifierFailed
	}
	go func() { _ = classifier.Wait() }()
	if err := os.WriteFile(filepath.Join(work, "lease", "classifier.pid"), []byte(fmt.Sprintln(classifier.Process.Pid)), 0600); err != nil {
		_ = classifier.Process.Kill()
		return nil, errTunnelWatchdogFailed
	}
	return classifier.Process, nil
}

type previewLease struct {
	dir         string
	args        []string
	watcherDone chan struct{}
}

func (l previewLease) state() string {
	data, _ := os.ReadFile(filepath.Join(l.dir, "lease", "state"))
	return strings.TrimSpace(string(data))
}

func (l previewLease) command(ctx context.Context, action string) *exec.Cmd {
	return exec.CommandContext(ctx, "/bin/sh", append([]string{filepath.Join(l.dir, "lease.sh"), action}, l.args...)...)
}

func (l *previewLease) watch() error {
	cmd := l.command(context.Background(), "watch")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	l.watcherDone = done
	go func() { _ = cmd.Wait(); close(done) }()
	return nil
}

func (l previewLease) call(ctx context.Context, action string) error {
	bounded, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()
	return l.command(bounded, action).Run()
}

func (l previewLease) renew(ctx context.Context) error {
	if err := l.call(ctx, "renew"); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errTunnelWatchdogFailed
	}
	return nil
}

func (l previewLease) wait(ctx context.Context, state string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for l.state() != state {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.watcherDone:
			return errTunnelWatchdogFailed
		case <-ticker.C:
		}
	}
	return nil
}

func (l previewLease) cleanup() bool {
	if l.watcherDone == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 13*time.Second)
	defer cancel()
	for l.state() != "reverted" {
		_ = l.call(ctx, "revert")
		select {
		case <-ctx.Done():
			return false
		case <-time.After(300 * time.Millisecond):
		}
	}
	select {
	case <-l.watcherDone:
		return true
	case <-ctx.Done():
		return false
	}
}

func (l previewLease) follow(ctx context.Context, network previewNetwork, xray, classifier *os.Process,
	allowFallback bool, probe func(context.Context) error, report func(string)) (runErr error) {
	const probeInterval = 10 * time.Second
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	defer func() {
		if !allowFallback && (errors.Is(runErr, errTunnelInterrupted) || errors.Is(runErr, errTunnelClassifierFailed)) {
			report("blocked")
		}
	}()
	nextProbe := time.Now().Add(probeInterval)
	nextRenewal := time.Now().Add(leaseRenewInterval)
	var health previewHealth
	for {
		if l.state() == "reverted" {
			return errTunnelWatchdogFailed
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.watcherDone:
			return errTunnelWatchdogFailed
		case now := <-ticker.C:
			current, err := readPreviewNetwork(ctx)
			if err != nil {
				return err
			}
			if current != network {
				return errTunnelNetworkUnsupported
			}
			if !now.Before(nextRenewal) {
				if err := l.renew(ctx); err != nil {
					return err
				}
				nextRenewal = time.Now().Add(leaseRenewInterval)
			}
			if classifier != nil && classifier.Signal(syscall.Signal(0)) != nil {
				return errTunnelClassifierFailed
			}
			if xray.Signal(syscall.Signal(0)) != nil {
				return errTunnelInterrupted
			}
			if !now.Before(nextProbe) {
				check, cancel := context.WithTimeout(ctx, 4*time.Second)
				err := probe(check)
				cancel()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				nextProbe = time.Now().Add(probeInterval)
				if confirmed := health.observe(err); confirmed != nil {
					return confirmed
				}
			}
		}
	}
}

func checkPreviewMarker(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 80 {
		return errTunnelCleanupFailed
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return errTunnelCleanupFailed
	}
	work := strings.TrimSpace(string(data))
	key, ok := strings.CutPrefix(filepath.Base(work), "glinet-reality-policy.")
	if filepath.Dir(work) != "/tmp" || !ok || len(key) != 6 {
		return errTunnelCleanupFailed
	}
	if _, err := hex.DecodeString(key); err != nil {
		return errTunnelCleanupFailed
	}
	if _, err := os.Lstat(work); errors.Is(err, os.ErrNotExist) {
		return os.Remove(path)
	}
	return errTunnelCleanupFailed
}

func initPreviewWorkspace(policy tunnelPolicy, config []byte) (string, string, error) {
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(id[:])
	work := "/tmp/glinet-reality-policy." + token[:6]
	if err := os.Mkdir(work, 0700); err != nil {
		return "", "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(work)
		}
	}()
	if err := os.Mkdir(filepath.Join(work, "lease"), 0700); err != nil {
		return "", "", err
	}
	for _, file := range []string{"lease.sh", "lease-clock.sh", "lan-policy.sh"} {
		data, err := os.ReadFile(filepath.Join(routingDir, file))
		if err != nil {
			return "", "", err
		}
		if err := os.WriteFile(filepath.Join(work, file), data, 0600); err != nil {
			return "", "", err
		}
	}
	if err := writePolicyInputs(work, policy, config); err != nil {
		return "", "", err
	}
	if len(policy.Domains) != 0 {
		if err := os.WriteFile(filepath.Join(work, "domain-alias-pool"), []byte(domainAliasPool.String()+"\n"), 0600); err != nil {
			return "", "", err
		}
	}
	if policy.guardDNSBase != 0 {
		if err := os.WriteFile(filepath.Join(work, "guard-domain-dns"), nil, 0600); err != nil {
			return "", "", err
		}
	}
	if err := os.WriteFile(filepath.Join(work, "packaged"), nil, 0600); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filepath.Join(work, "lease", "controller.pid"), []byte(fmt.Sprintln(os.Getpid())), 0600); err != nil {
		return "", "", err
	}
	ok = true
	return work, token, nil
}
