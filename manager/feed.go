package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const maxFeed = 1024 * 1024

var (
	errSource = errors.New("invalid-source")
	errFeed   = errors.New("invalid-feed")
	errEmpty  = errors.New("no-supported-profiles")
	errLarge  = errors.New("feed-too-large")
	errTLS    = errors.New("fetch-failed")
	errHTTP   = errors.New("unexpected-http-status")
)

func sourceURL(input string) (*url.URL, error) {
	if len(input) > 4096 || strings.ContainsAny(input, "\r\n\t ") {
		return nil, errSource
	}
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errSource
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	_, valid := tunnelDestination(host)
	if !valid || net.ParseIP(host) != nil || strings.HasPrefix(host, "*.") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
		return nil, errSource
	}
	return u, nil
}

func feedClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialFeed
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{
		Transport: transport,
		Timeout:   12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

var restrictedRemoteNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var publicRemoteIPv6 = netip.MustParsePrefix("2000::/3")

func publicRemoteAddress(address netip.Addr) bool {
	if address.Zone() != "" {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() ||
		address.Is6() && !publicRemoteIPv6.Contains(address) {
		return false
	}
	for _, network := range restrictedRemoteNetworks {
		if network.Contains(address) {
			return false
		}
	}
	return true
}

func localPrefixes() ([]netip.Prefix, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var prefixes []netip.Prefix
	for _, address := range addresses {
		// Treat unusual or scoped interface addresses as unusable, as in dialFeed.
		if prefix, err := netip.ParsePrefix(address.String()); err == nil {
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes, nil
}

func dialFeed(ctx context.Context, network, endpoint string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || port != "443" {
		return nil, errSource
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, errTLS
	}
	local, err := localPrefixes()
	if err != nil {
		return nil, errTLS
	}
	localAddresses := make(map[netip.Addr]bool, len(local))
	for _, prefix := range local {
		localAddresses[prefix.Addr().Unmap()] = true
	}
	for _, address := range addresses {
		if !publicRemoteAddress(address) || localAddresses[address.Unmap()] {
			return nil, errSource
		}
	}
	// Use the checked addresses directly so connecting cannot resolve the host again.
	dialer := net.Dialer{Timeout: 2500 * time.Millisecond}
	for _, address := range addresses {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errTLS
}

func fetchFeed(ctx context.Context, address string) ([]byte, error) {
	u, err := sourceURL(address)
	if err != nil {
		return nil, err
	}
	client := feedClient()
	defer client.CloseIdleConnections()
	return downloadFeed(ctx, client, u)
}

func downloadFeed(ctx context.Context, client *http.Client, u *url.URL) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errSource
	}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errSource) {
			return nil, errSource
		}
		return nil, errTLS
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errHTTP
	}
	if res.ContentLength > maxFeed {
		return nil, errLarge
	}
	return readBounded(res.Body, maxFeed)
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, errFeed
	}
	if int64(len(data)) > limit {
		return nil, errLarge
	}
	return data, nil
}

func feedLines(data []byte) ([]string, error) {
	if !utf8.Valid(data) {
		return nil, errFeed
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if text == "" {
		return nil, errEmpty
	}
	lines := strings.Split(text, "\n")
	plain := false
	for _, line := range lines {
		if validScheme(strings.TrimSpace(line)) {
			plain = true
			break
		}
	}
	if !plain {
		compact := strings.Join(strings.Fields(text), "")
		var decoded []byte
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if candidate, err := encoding.DecodeString(compact); err == nil {
				decoded = candidate
				break
			}
		}
		if decoded == nil || !utf8.Valid(decoded) {
			return nil, errFeed
		}
		lines = strings.Split(strings.TrimPrefix(string(decoded), "\ufeff"), "\n")
	}
	if len(lines) > 4096 {
		return nil, errFeed
	}
	var urls []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !validScheme(line) {
			return nil, errFeed
		}
		urls = append(urls, line)
	}
	if len(urls) == 0 {
		return nil, errEmpty
	}
	return urls, nil
}

func validScheme(line string) bool {
	scheme, value, ok := strings.Cut(line, "://")
	if !ok || scheme == "" || value == "" {
		return false
	}
	for _, ch := range strings.ToLower(scheme) {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || strings.ContainsRune("+.-", ch)) {
			return false
		}
	}
	return true
}
