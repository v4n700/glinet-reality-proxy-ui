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
	routingDir     = "/usr/libexec/glinet-reality"
	previewSeconds = 120
)

type previewNetwork struct {
	bridge, subnet, gateway, wan string
}

type previewResolver struct {
	Address string `json:"address"`
	Host    string `json:"host"`
}

func attachPackagedTunnel(ctx context.Context, s *store, socket string) {
	if socket != "/var/run/glinet-reality/panel.sock" || s.root != "/etc/glinet-reality" {
		return
	}
	runtime := newTunnelRuntime(ctx, packagedTunnelDriver(filepath.Dir(socket)))
	runtime.trialSeconds = previewSeconds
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

func previewPorts() (int, error) {
	for tries := 0; tries < 20; tries++ {
		var random [2]byte
		if _, err := rand.Read(random[:]); err != nil {
			return 0, err
		}
		base := 22000 + int(uint16(random[0])<<8|uint16(random[1]))%7000
		var listeners []interface{ Close() error }
		for port := base; port < base+4; port++ {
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
		if len(listeners) == 8 {
			return base, nil
		}
	}
	return 0, errTunnelNetworkUnsupported
}

func previewXrayConfig(ctx context.Context, node profile, wan string, proxyPort int, resolver previewResolver) ([]byte, error) {
	if node.Flow == "xtls-rprx-vision" {
		node.Flow = "xtls-rprx-vision-udp443"
	}
	outbound, err := realityOutbound(ctx, node, wan)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"log": map[string]string{"access": "none", "loglevel": "error"},
		"inbounds": []map[string]any{
			{
				"listen": "127.0.0.1", "port": proxyPort, "protocol": "tunnel",
				"settings":       map[string]any{"allowedNetwork": "tcp,udp", "followRedirect": true},
				"streamSettings": map[string]any{"sockopt": map[string]string{"tproxy": "tproxy"}},
			},
			{
				"listen": "127.0.0.1", "port": proxyPort + 2, "protocol": "tunnel",
				"settings": map[string]any{"allowedNetwork": "udp", "rewriteAddress": resolver.Address, "rewritePort": 443},
			},
		},
		"outbounds": []map[string]any{outbound},
	})
}

func packagedTunnelDriver(runtime string) tunnelDriver {
	return func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) (runErr error) {
		network, err := readPreviewNetwork(ctx)
		if err != nil {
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
		port, err := previewPorts()
		if err != nil {
			return errTunnelNetworkUnsupported
		}
		if _, err := probeXray(ctx, packagedXray, node, network.wan, "status"); err != nil {
			if errors.Is(err, errXrayUnavailable) || errors.Is(err, errSocksUnavailable) {
				return err
			}
			return errTunnelStartFailed
		}
		config, err := previewXrayConfig(ctx, node, network.wan, port, upstream)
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
				network.gateway, strconv.Itoa(port), strconv.Itoa(port + 3), token, strconv.Itoa(previewSeconds), "/usr/sbin/dnsmasq"},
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
		relay, err := dohrelay.Start(ctx, net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)), strconv.Itoa(port+2), upstream.Host)
		if err != nil {
			return errTunnelDNSRelayFailed
		}
		defer relay.Close()
		dnsHost := previewDNSHost(policy.Domains)
		if err := probePreviewDNS(ctx, "udp4", port+1, dnsHost); err != nil {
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
		classifier := exec.Command("/usr/sbin/dnsmasq", "--conf-file="+filepath.Join(work, "lease", "dnsmasq.conf"))
		classifier.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		if err := classifier.Start(); err != nil {
			return errTunnelClassifierFailed
		}
		go func() { _ = classifier.Wait() }()
		if err := os.WriteFile(filepath.Join(work, "lease", "classifier.pid"), []byte(fmt.Sprintln(classifier.Process.Pid)), 0600); err != nil {
			_ = classifier.Process.Kill()
			return errTunnelWatchdogFailed
		}
		// Start only forks dnsmasq. Wait for a TCP answer before probing UDP,
		// which can fail immediately if dnsmasq has not bound the port yet.
		for _, protocol := range []string{"tcp4", "udp4"} {
			if err := probePreviewDNS(ctx, protocol, port+3, dnsHost); err != nil {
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
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := lease.call(context.WithoutCancel(ctx), "apply"); err != nil {
			return errTunnelPolicyApplyFailed
		}
		report("connected")
		return lease.follow(ctx, network, xray.Process, classifier.Process, report)
	}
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

func (l previewLease) wait(ctx context.Context, state string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for l.state() != state {
		select {
		case <-ctx.Done():
			return ctx.Err()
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

func (l previewLease) follow(ctx context.Context, network previewNetwork, xray, classifier *os.Process, report func(string)) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	blocked := false
	for {
		if l.state() == "reverted" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if !blocked && (xray.Signal(syscall.Signal(0)) != nil || classifier.Signal(syscall.Signal(0)) != nil) {
				blocked = true
				report("blocked")
			}
			current, err := readPreviewNetwork(ctx)
			if err != nil {
				return err
			}
			if current != network {
				return errTunnelNetworkUnsupported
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
	if err := os.WriteFile(filepath.Join(work, "packaged"), nil, 0600); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filepath.Join(work, "lease", "controller.pid"), []byte(fmt.Sprintln(os.Getpid())), 0600); err != nil {
		return "", "", err
	}
	ok = true
	return work, token, nil
}
