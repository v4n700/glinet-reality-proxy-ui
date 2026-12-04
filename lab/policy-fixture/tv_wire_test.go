package main

import (
	"encoding/binary"
	"testing"

	"golang.org/x/net/bpf"
)

func TestTVWireFilterAndCounters(t *testing.T) {
	const tv = 0xc0a80202
	vm, err := bpf.NewVM(tvHeaderFilter(tv))
	if err != nil {
		t.Fatal(err)
	}
	var counters tvWireCounters
	for _, sample := range []struct {
		source, destination   uint32
		protocol, flags       byte
		sourcePort, destPort  uint16
		size, wantHeaderBytes int
	}{
		{tv, 0xc0000253, 17, 0, 51200, 53, 65, 28},
		{0xc0000253, tv, 17, 0, 53, 51200, 80, 28},
		{tv, 0xc0000253, 6, 2, 51200, 443, 48, 40},
		{0xc0000253, tv, 6, 18, 443, 51200, 48, 40},
		{0xc0000253, tv, 6, 16, 443, 51200, 100, 40},
		{0xc0000253, 0xc0a80203, 6, 16, 443, 51200, 100, 0},
	} {
		ip := make([]byte, sample.size)
		ip[0], ip[9], ip[32], ip[33] = 0x45, sample.protocol, 0x50, sample.flags
		binary.BigEndian.PutUint16(ip[2:], uint16(sample.size))
		binary.BigEndian.PutUint32(ip[12:], sample.source)
		binary.BigEndian.PutUint32(ip[16:], sample.destination)
		binary.BigEndian.PutUint16(ip[20:], sample.sourcePort)
		binary.BigEndian.PutUint16(ip[22:], sample.destPort)
		n, err := vm.Run(ip)
		if err != nil || n != sample.wantHeaderBytes {
			t.Fatalf("bpf accepted %d bytes, want %d: %v", n, sample.wantHeaderBytes, err)
		}
		counters.add(ip[:n], tv)
	}
	want := tvWireCounters{dnsQueries: 1, dnsReplies: 1, tcpSYN: 1, tcpSYNACK: 1, tcpDownBytes: 68}
	if counters != want {
		t.Fatalf("counters = %+v, want %+v", counters, want)
	}
}
