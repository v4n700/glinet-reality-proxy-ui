package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/quic-go/quic-go/http3"
)

const probeTimeout = 2 * time.Second
const fixtureName = "reality-policy.invalid"

var errUnreachable = errors.New("fixture destination unreachable")
var fixtureAddresses = []string{"198.51.100.2", "198.51.100.3", "2001:db8:61:2::2", "2001:db8:61:2::3"}

func serveDatagramsAndQUIC(token string, tlsConfig *tls.Config, handler http.Handler) {
	for _, address := range fixtureAddresses {
		go serveOrStop(func() error {
			return servePackets(address, 18081, func(packet []byte, peer netip.Addr) []byte {
				if string(packet) != token {
					return nil
				}
				return []byte(token + " " + peer.String())
			})
		})
		go serveOrStop(func() error { return servePackets(address, 53, dnsAnswer) })
		go serveOrStop(func() error { return serveDNSTCP(address) })
		server := http3.Server{
			Addr: net.JoinHostPort(address, "443"), TLSConfig: tlsConfig.Clone(),
			Handler: handler, ReadHeaderTimeout: time.Second,
		}
		go serveOrStop(server.ListenAndServe)
	}
}

func serveOrStop(serve func() error) {
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func servePackets(address string, port int, respond func([]byte, netip.Addr) []byte) error {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(address), Port: port})
	if err != nil {
		return err
	}
	defer conn.Close()
	buffer := make([]byte, 1024)
	for {
		n, peer, err := conn.ReadFromUDPAddrPort(buffer)
		if err != nil {
			return err
		}
		if answer := respond(buffer[:n], peer.Addr().Unmap()); answer != nil {
			_, _ = conn.WriteToUDPAddrPort(answer, peer)
		}
	}
}

func probeFixture(mode, destination, token, trustFile string) (string, error) {
	if !slices.Contains(fixtureAddresses, destination) {
		return "", errors.New("destination lies outside the fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	var reply string
	var err error
	switch mode {
	case "udp":
		reply, err = probeEcho(ctx, destination, token)
	case "dns-udp", "dns-tcp":
		reply, err = probeDNS(ctx, mode[4:], destination, probeDNSName)
	case "quic":
		reply, err = probeQUIC(ctx, destination, trustFile)
	default:
		return "", errors.New("unknown fixture protocol")
	}
	if err == nil {
		return reply, nil
	}
	var networkErr net.Error
	if (errors.As(err, &networkErr) && networkErr.Timeout()) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%w: %v", errUnreachable, err)
	}
	return "", err
}

func probeEcho(ctx context.Context, address, token string) (string, error) {
	conn, err := dialFixture(ctx, "udp", address, "18081")
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, token); err != nil {
		return "", err
	}
	var response [128]byte
	n, err := conn.Read(response[:])
	return string(response[:n]), err
}

func dialFixture(ctx context.Context, protocol, address, port string) (net.Conn, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, protocol, net.JoinHostPort(address, port))
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func probeQUIC(ctx context.Context, address, trustFile string) (string, error) {
	cert, err := os.ReadFile(trustFile)
	if err != nil {
		return "", err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(cert) {
		return "", errors.New("invalid fixture certificate")
	}
	transport := &http3.Transport{TLSClientConfig: &tls.Config{
		RootCAs: roots, ServerName: fixtureName, MinVersion: tls.VersionTLS13,
	}}
	defer transport.Close()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort(address, "443")+"/", nil)
	if err != nil {
		return "", err
	}
	response, err := transport.RoundTrip(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.ProtoMajor != 3 || response.StatusCode != http.StatusOK {
		return "", errors.New("unexpected HTTP/3 response")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 128))
	return string(body), err
}
