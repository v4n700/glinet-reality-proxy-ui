//go:build linux

// flint-policy-helper runs the isolated routing lab on a Linux router.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) < 3 {
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "supervise":
		err = supervise(os.Args[2:])
	case "private-run":
		err = runPrivate(os.Args[2:])
	case "watch-lease":
		err = startLeaseWatchdog(os.Args[2:])
	case "check-tv":
		err = checkTVProbe(os.Args[2:])
	case "trace-tv":
		err = traceTVWire(os.Args[2:])
	case "serve-tv-doh":
		err = serveTVDoH(os.Args[2:])
	case "compile-split-list":
		if len(os.Args) != 3 || os.Args[2] != "-" {
			os.Exit(2)
		}
		err = writeSplitList(os.Stdin, os.Stdout)
	case "origin":
		if len(os.Args) != 4 {
			os.Exit(2)
		}
		err = serveFixture(os.Args[2], os.Args[3])
	case "management":
		err = serveFixture(os.Args[2], "")
	case "resolve":
		name := os.Args[2]
		if len(os.Args) != 3 || (name != selectedDNSName && name != directDNSName) {
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		var reply string
		reply, err = probeDNS(ctx, "udp", "192.0.2.1", name)
		cancel()
		if err == nil {
			fmt.Fprintln(os.Stdout, reply)
		}
	case "resolve-origin":
		protocol := os.Args[2]
		if len(os.Args) != 3 || (protocol != "tcp" && protocol != "udp") {
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		var reply string
		reply, err = probeDNS(ctx, protocol, "192.0.2.1", probeDNSName)
		cancel()
		if err == nil {
			fmt.Fprintln(os.Stdout, reply)
		}
	case "resolve-lan":
		if len(os.Args) != 6 {
			os.Exit(2)
		}
		var reply string
		reply, err = probeLANResolver(os.Args[2], os.Args[3], os.Args[4], os.Args[5])
		if err == nil {
			fmt.Fprintln(os.Stdout, reply)
		}
	case "probe":
		if len(os.Args) != 6 {
			os.Exit(2)
		}
		var reply string
		reply, err = probeFixture(os.Args[2], os.Args[3], os.Args[4], os.Args[5])
		if err == nil {
			fmt.Fprintln(os.Stdout, reply)
		} else if errors.Is(err, errUnreachable) {
			os.Exit(3)
		}
	default:
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func probeLANResolver(family, protocol, name, port string) (string, error) {
	address := "192.0.2.1"
	switch family {
	case "4":
	case "6":
		address = "2001:db8:61:1::1"
	default:
		return "", errors.New("invalid fixture DNS family")
	}
	host := privateDNSName
	switch name {
	case "private":
	case "direct":
		host = directDNSName
	default:
		return "", errors.New("invalid fixture DNS query")
	}
	if protocol != "tcp" && protocol != "udp" || port != "53" && port != "15355" {
		return "", errors.New("invalid fixture DNS endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	return probeDNSPort(ctx, protocol, address, port, host)
}

func supervise(args []string) error {
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, 135*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"private-run"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNS}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 6 * time.Second
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func runPrivate(args []string) error {
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return errors.New("private mount propagation unavailable")
	}
	if err := syscall.Mount("tmpfs", "/var/run", "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV, "mode=0755,size=1m"); err != nil {
		return errors.New("private runtime directory unavailable")
	}
	argv := append([]string{"sh"}, args...)
	return syscall.Exec("/bin/sh", argv, os.Environ())
}

func serveFixture(token, trustFile string) error {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			http.Error(w, "bad fixture peer", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprint(w, token+" "+address)
	})
	address := ":18080"
	if trustFile == "" {
		address = "192.0.2.1:18080"
	} else {
		config, err := fixtureTLS()
		if err != nil {
			return err
		}
		if err := os.WriteFile(trustFile, pem.EncodeToMemory(&pem.Block{
			Type: "CERTIFICATE", Bytes: config.Certificates[0].Certificate[0],
		}), 0600); err != nil {
			return err
		}
		serveDatagramsAndQUIC(token, config.Clone(), handler)
		decoy := &http.Server{Addr: "198.51.100.3:18443", Handler: handler, TLSConfig: config, ReadHeaderTimeout: time.Second}
		go func() {
			if err := decoy.ListenAndServeTLS("", ""); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}()
	}
	server := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: time.Second}
	return server.ListenAndServe()
}

func fixtureTLS() (*tls.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{fixtureName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519},
		Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}},
	}, nil
}
