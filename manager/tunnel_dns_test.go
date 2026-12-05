package main

import (
	"context"
	"net"
	"testing"
	"time"

	"flint-reality/subscriptions/dohrelay"
)

func TestPreviewDNSWaitsForClassifierListener(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().(*net.TCPAddr)
	_ = listener.Close()
	served := make(chan error, 1)
	time.AfterFunc(250*time.Millisecond, func() {
		listener, err := net.ListenTCP("tcp4", address)
		if err != nil {
			served <- err
			return
		}
		defer listener.Close()
		_ = listener.SetDeadline(time.Now().Add(2 * time.Second))
		conn, err := listener.Accept()
		if err != nil {
			served <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		query, err := dohrelay.ReadFrame(conn)
		if err == nil {
			query[2] |= 0x80 // Reply with NOERROR and the same question.
			err = dohrelay.WriteFrame(conn, query)
		}
		served <- err
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := probePreviewDNS(ctx, "tcp4", address.Port, "fixture.example", false); err != nil {
		t.Fatal(err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
