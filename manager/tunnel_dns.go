package main

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"flint-reality/subscriptions/dohrelay"
	"golang.org/x/net/dns/dnsmessage"
)

func previewDNSHost(domains []string) string {
	for _, domain := range domains {
		if !strings.HasPrefix(domain, "*.") {
			return domain
		}
	}
	return "www.youtube.com"
}

func probePreviewDNS(ctx context.Context, network string, port int, host string) error {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return err
	}
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: 1, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	wire, err := query.Pack()
	if err != nil {
		return err
	}
	check, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	conn, err := dialer.DialContext(check, network, address)
	if err != nil && network == "tcp4" {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for err != nil {
			select {
			case <-check.Done():
				return check.Err()
			case <-ticker.C:
				conn, err = dialer.DialContext(check, network, address)
			}
		}
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(check, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := check.Deadline()
	_ = conn.SetDeadline(deadline)
	var data []byte
	if network == "tcp4" {
		if err := dohrelay.WriteFrame(conn, wire); err != nil {
			return err
		}
		data, err = dohrelay.ReadFrame(conn)
	} else {
		if _, err := conn.Write(wire); err != nil {
			return err
		}
		var buf [4096]byte
		n, readErr := conn.Read(buf[:])
		data, err = buf[:n], readErr
	}
	if err != nil {
		return err
	}
	var reply dnsmessage.Message
	if reply.Unpack(data) != nil || !reply.Response || reply.ID != query.ID ||
		len(reply.Questions) != 1 || reply.Questions[0] != query.Questions[0] ||
		reply.RCode != dnsmessage.RCodeSuccess && reply.RCode != dnsmessage.RCodeNameError {
		return errors.New("invalid DNS probe reply")
	}
	return nil
}
