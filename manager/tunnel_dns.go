package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"

	"flint-reality/subscriptions/dohrelay"
	"golang.org/x/net/dns/dnsmessage"
)

func probePreviewDNS(ctx context.Context, network string, port int, host string, expectAlias bool) error {
	reply, err := queryPreviewDNS(ctx, network, port, host, dnsmessage.TypeA)
	if err != nil {
		return err
	}
	if expectAlias {
		if reply.RCode == dnsmessage.RCodeSuccess && len(reply.Answers) == 1 && reply.Answers[0].Header.Name == reply.Questions[0].Name {
			if answer, ok := reply.Answers[0].Body.(*dnsmessage.AResource); ok && domainAliasPool.Contains(netip.AddrFrom4(answer.A)) {
				return nil
			}
		}
		return errors.New("invalid DNS alias probe reply")
	}
	return nil
}

func queryPreviewDNS(ctx context.Context, network string, port int, host string, qtype dnsmessage.Type) (dnsmessage.Message, error) {
	return queryDNSAt(ctx, network, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), host, qtype)
}

func queryDNSAt(ctx context.Context, network, address, host string, qtype dnsmessage.Type) (dnsmessage.Message, error) {
	var reply dnsmessage.Message
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return reply, err
	}
	query := dnsmessage.Message{Header: dnsmessage.Header{ID: 1, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: qtype, Class: dnsmessage.ClassINET}}}
	wire, err := query.Pack()
	if err != nil {
		return reply, err
	}
	check, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	conn, err := dialer.DialContext(check, network, address)
	if err != nil && network == "tcp4" {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for err != nil {
			select {
			case <-check.Done():
				return reply, check.Err()
			case <-ticker.C:
				conn, err = dialer.DialContext(check, network, address)
			}
		}
	}
	if err != nil {
		return reply, err
	}
	defer conn.Close()
	stop := context.AfterFunc(check, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := check.Deadline()
	_ = conn.SetDeadline(deadline)
	var data []byte
	if network == "tcp4" {
		if err := dohrelay.WriteFrame(conn, wire); err != nil {
			return reply, err
		}
		data, err = dohrelay.ReadFrame(conn)
	} else {
		if _, err := conn.Write(wire); err != nil {
			return reply, err
		}
		var buf [4096]byte
		n, readErr := conn.Read(buf[:])
		data, err = buf[:n], readErr
	}
	if err != nil {
		return reply, err
	}
	if reply.Unpack(data) != nil || !reply.Response || reply.ID != query.ID ||
		len(reply.Questions) != 1 || reply.Questions[0] != query.Questions[0] ||
		reply.RCode != dnsmessage.RCodeSuccess && reply.RCode != dnsmessage.RCodeNameError {
		return reply, errors.New("invalid DNS probe reply")
	}
	return reply, nil
}
