package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// A standard DNS wire query for the A record of example.com, encoded as base64url.
const xrayProbeURL = "https://cloudflare-dns.com/dns-query?dns=AAABAAABAAAAAAAAB2V4YW1wbGUDY29tAAABAAE"
const youtubeProbeURL = "https://www.youtube.com/"

var (
	errSocksUnavailable  = errors.New("socks-unavailable")
	errProbeTimeout      = errors.New("probe-timeout")
	errProbeHTTPS        = errors.New("https-probe-failed")
	errProbeHTTPResponse = errors.New("unexpected-https-response")
)

func probeXray(ctx context.Context, binary string, node profile, outboundInterface, target string) (summary, error) {
	_, result, err := probeXrayEndpoint(ctx, binary, node, outboundInterface, target, false)
	return result, err
}

// Probe each permitted candidate using its numeric address. The working address
// is returned so the caller can start its tunnel with exactly the same peer.
func probeXrayEndpoint(ctx context.Context, binary string, node profile, outboundInterface, target string, ipv4Only bool) (netip.Addr, summary, error) {
	if !filepath.IsAbs(binary) {
		return netip.Addr{}, summary{}, errSettings
	}
	address := xrayProbeURL
	switch target {
	case "status", "tv-network":
	case "youtube":
		address = youtubeProbeURL
	default:
		return netip.Addr{}, summary{}, errSettings
	}
	check := func(ctx context.Context, client *http.Client) (summary, error) {
		if target == "tv-network" {
			return probeTVNetwork(ctx, client), nil
		}
		return probeHTTPS(ctx, client, address)
	}

	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	local, err := localPrefixes()
	if err != nil {
		return netip.Addr{}, summary{}, errXrayEndpointUnavailable
	}
	endpoints, err := resolveXrayEndpoints(ctx, node.Host, ipv4Only, net.DefaultResolver.LookupNetIP, local)
	if err != nil {
		return netip.Addr{}, summary{}, err
	}
	var result summary
	// Preserve DNS order and bound retries across the entire probe.
	for _, endpoint := range endpoints[:min(len(endpoints), 4)] {
		if ctx.Err() != nil {
			return netip.Addr{}, result, errProbeTimeout
		}
		if err = checkXrayEndpointRoute(ctx, endpoint, outboundInterface); err != nil {
			continue
		}
		node.Host = endpoint.String()
		result, err = withXrayProbe(ctx, binary, node, outboundInterface, check)
		if err == nil {
			return endpoint, result, nil
		}
		if !errors.Is(err, errProbeHTTPS) && !errors.Is(err, errProbeTimeout) {
			break
		}
	}
	return netip.Addr{}, result, err
}

func withXrayProbe(ctx context.Context, binary string, node profile, outboundInterface string,
	check func(context.Context, *http.Client) (summary, error),
) (summary, error) {
	if !filepath.IsAbs(binary) {
		return summary{}, errSettings
	}
	if outboundInterface != "" {
		iface, err := net.InterfaceByName(outboundInterface)
		if err != nil || iface.Flags&net.FlagUp == 0 {
			return summary{}, errSettings
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return summary{}, errSocksUnavailable
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	account := socksAccount{User: rand.Text(), Pass: rand.Text()}
	config, err := xrayConfig(ctx, node, []socksInbound{{
		Listen: "127.0.0.1", Port: port, Protocol: "socks",
		Settings: socksSettings{Auth: "password", Accounts: []socksAccount{account}},
	}}, outboundInterface)
	if err != nil {
		return summary{}, err
	}
	defer clear(config)

	cmd := exec.CommandContext(ctx, binary, "run", "-c", "stdin:")
	cmd.Stdin = bytes.NewReader(config)
	if err := cmd.Start(); err != nil {
		return summary{}, errXrayUnavailable
	}
	stopped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(stopped)
	}()
	defer func() {
		cancel()
		<-stopped
	}()

	socksAddress := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if err := waitProbeSocks(ctx, socksAddress, stopped); err != nil {
		return summary{}, err
	}
	if !ownsProbeListener(cmd.Process.Pid, port) {
		return summary{}, errSocksUnavailable
	}
	proxy := &url.URL{Scheme: "socks5h", Host: socksAddress, User: url.UserPassword(account.User, account.Pass)}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return check(ctx, client)
}

func waitProbeSocks(ctx context.Context, address string, stopped <-chan struct{}) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	for {
		select {
		case <-ctx.Done():
			return errSocksUnavailable
		case <-stopped:
			return errXrayUnavailable
		case <-ticker.C:
			connection, err := dialer.DialContext(ctx, "tcp4", address)
			if err == nil {
				_ = connection.Close()
				return nil
			}
		}
	}
}

func probeHTTPS(ctx context.Context, client *http.Client, address string) (summary, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return summary{}, errProbeHTTPS
	}
	if address == xrayProbeURL {
		request.Header.Set("Accept", "application/dns-message")
	}
	start := time.Now()
	reply, err := client.Do(request)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return summary{}, errProbeTimeout
		}
		return summary{}, errProbeHTTPS
	}
	defer reply.Body.Close()
	result := summary{HTTPSStatus: reply.StatusCode, HTTPSResponseMs: time.Since(start).Milliseconds()}
	if reply.StatusCode < 200 || reply.StatusCode >= 300 {
		return result, errProbeHTTPResponse
	}
	result.State = "xray-https-passed"
	return result, nil
}

func readProbeProfile(ctx context.Context, input io.Reader) (profile, error) {
	data, err := readBounded(input, 4096)
	if err != nil {
		return profile{}, err
	}
	defer clear(data)
	imported, err := importFeed(ctx, data, settings{})
	if err != nil || imported.received != 1 || len(imported.profiles) != 1 {
		return profile{}, errFeed
	}
	return imported.profiles[0], nil
}
