package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	probeDNSName    = "origin.policy.invalid."
	selectedDNSName = "selected.policy.invalid."
	directDNSName   = "direct.policy.invalid."
	privateDNSName  = "private.policy.invalid."
)

func dnsAnswer(packet []byte, peer netip.Addr) []byte {
	var query dnsmessage.Message
	if query.Unpack(packet) != nil || query.Response || len(query.Questions) != 1 {
		return nil
	}
	question := query.Questions[0]
	if question.Class != dnsmessage.ClassINET {
		return nil
	}
	ipv4, ipv6, ok := fixtureDNSAddresses(question.Name.String(), peer)
	if !ok {
		return nil
	}
	var body dnsmessage.ResourceBody
	switch question.Type {
	case dnsmessage.TypeA:
		body = &dnsmessage.AResource{A: netip.MustParseAddr(ipv4).As4()}
	case dnsmessage.TypeAAAA:
		body = &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr(ipv6).As16()}
	default:
		return nil
	}
	reply := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: query.ID, Response: true, Authoritative: true},
		Questions: query.Questions,
		Answers:   []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET}, Body: body}},
	}
	answer, err := reply.Pack()
	if err != nil {
		return nil
	}
	return answer
}

func fixtureDNSAddresses(name string, peer netip.Addr) (string, string, bool) {
	switch name {
	case privateDNSName:
		switch peer.String() {
		case "198.51.100.1":
			return "198.51.100.3", "2001:db8:61:2::3", true
		case "198.51.100.2":
			return "198.51.100.2", "2001:db8:61:2::2", true
		}
	case selectedDNSName, directDNSName:
		if peer.String() != "198.51.100.1" {
			return "", "", false
		}
		if name == selectedDNSName {
			return "198.51.100.2", "2001:db8:61:2::2", true
		}
		return "198.51.100.3", "2001:db8:61:2::3", true
	case probeDNSName:
		switch peer.String() {
		case "198.51.100.2", "2001:db8:61:2::2":
			return "192.0.2.12", "2001:db8:61:3::12", true
		case "192.0.2.2", "2001:db8:61:1::2":
			return "192.0.2.11", "2001:db8:61:3::11", true
		}
	}
	return "", "", false
}

func serveDNSTCP(address string) error {
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP(address), Port: 53})
	if err != nil {
		return err
	}
	defer listener.Close()
	for {
		conn, err := listener.AcceptTCP()
		if err != nil {
			return err
		}
		go serveDNSConn(conn)
	}
}

func serveDNSConn(conn *net.TCPConn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(probeTimeout))
	query, err := readDNSFrame(conn)
	if err != nil {
		return
	}
	if answer := dnsAnswer(query, conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()); answer != nil {
		_ = writeDNSFrame(conn, answer)
	}
}

func readDNSFrame(reader io.Reader) ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(reader, size[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint16(size[:])
	if length < 12 || length > 4096 {
		return nil, errors.New("invalid DNS frame size")
	}
	packet := make([]byte, length)
	_, err := io.ReadFull(reader, packet)
	return packet, err
}

func writeDNSFrame(writer io.Writer, packet []byte) error {
	frame := binary.BigEndian.AppendUint16(make([]byte, 0, len(packet)+2), uint16(len(packet)))
	_, err := writer.Write(append(frame, packet...))
	return err
}

func probeDNS(ctx context.Context, protocol, destination, host string) (string, error) {
	return probeDNSPort(ctx, protocol, destination, "53", host)
}

func probeDNSPort(ctx context.Context, protocol, destination, port, host string) (string, error) {
	name, err := dnsmessage.NewName(host)
	if err != nil {
		return "", err
	}
	a, err := dnsExchange(ctx, protocol, destination, port, name, dnsmessage.TypeA)
	if err != nil {
		return "", err
	}
	aaaa, err := dnsExchange(ctx, protocol, destination, port, name, dnsmessage.TypeAAAA)
	if err != nil {
		return "", err
	}
	return a.String() + " " + aaaa.String(), nil
}

func newDNSQuery(name dnsmessage.Name, queryType dnsmessage.Type) (dnsmessage.Message, error) {
	var transaction [2]byte
	if _, err := rand.Read(transaction[:]); err != nil {
		return dnsmessage.Message{}, err
	}
	return dnsmessage.Message{
		Header:    dnsmessage.Header{ID: binary.BigEndian.Uint16(transaction[:]), RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: queryType, Class: dnsmessage.ClassINET}},
	}, nil
}

func dnsExchange(ctx context.Context, protocol, destination, port string, name dnsmessage.Name, queryType dnsmessage.Type) (netip.Addr, error) {
	query, err := newDNSQuery(name, queryType)
	if err != nil {
		return netip.Addr{}, err
	}
	payload, err := query.Pack()
	if err != nil {
		return netip.Addr{}, err
	}
	conn, err := dialFixture(ctx, protocol, destination, port)
	if err != nil {
		return netip.Addr{}, err
	}
	defer conn.Close()
	var reply []byte
	if protocol == "tcp" {
		if err = writeDNSFrame(conn, payload); err == nil {
			reply, err = readDNSFrame(conn)
		}
	} else if _, err = conn.Write(payload); err == nil {
		buffer := make([]byte, 4096)
		var count int
		count, err = conn.Read(buffer)
		reply = buffer[:count]
	}
	if err != nil {
		return netip.Addr{}, err
	}
	return addressFromDNSResponse(query, reply)
}

func addressFromDNSResponse(query dnsmessage.Message, reply []byte) (netip.Addr, error) {
	var response dnsmessage.Message
	if response.Unpack(reply) != nil || response.ID != query.ID || !response.Response || response.Truncated ||
		response.RCode != dnsmessage.RCodeSuccess || len(response.Questions) != 1 || response.Questions[0] != query.Questions[0] {
		return netip.Addr{}, errors.New("unexpected DNS response")
	}
	for _, resource := range response.Answers {
		if resource.Header.Type != query.Questions[0].Type {
			continue
		}
		switch answer := resource.Body.(type) {
		case *dnsmessage.AResource:
			return netip.AddrFrom4(answer.A), nil
		case *dnsmessage.AAAAResource:
			return netip.AddrFrom16(answer.AAAA), nil
		}
	}
	return netip.Addr{}, errors.New("unexpected DNS answer type")
}
