package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

func traceTVWire(args []string) error {
	if len(args) != 2 {
		return errors.New("invalid TV trace arguments")
	}
	iface, err := net.InterfaceByName(args[0])
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(args[1])
	if err != nil || !addr.Is4() || addr.IsLoopback() || addr.IsUnspecified() {
		return errors.New("invalid TV address")
	}
	wireIP := addr.As4()
	address := binary.BigEndian.Uint32(wireIP[:])
	// Linux runs the outgoing packet tap for ETH_P_ALL sockets. Select
	// IPv4 in the locked filter so ingress and egress use the same path.
	ipv4 := []bpf.Instruction{
		bpf.LoadExtension{Num: bpf.ExtProto},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: unix.ETH_P_IP, SkipTrue: 1},
		bpf.RetConstant{},
	}
	instructions, err := bpf.Assemble(append(ipv4, tvHeaderFilter(address)...))
	if err != nil {
		return err
	}
	filter := make([]unix.SockFilter, len(instructions))
	for i, instruction := range instructions {
		filter[i] = unix.SockFilter{Code: instruction.Op, Jt: instruction.Jt, Jf: instruction.Jf, K: instruction.K}
	}

	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	program := &unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, program); err != nil {
		return err
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_LOCK_FILTER, 1); err != nil {
		return err
	}
	var etherType [2]byte
	binary.BigEndian.PutUint16(etherType[:], unix.ETH_P_ALL)
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: binary.NativeEndian.Uint16(etherType[:]), Ifindex: iface.Index}); err != nil {
		return err
	}
	timeout := unix.NsecToTimeval(int64(250 * time.Millisecond))
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout); err != nil {
		return err
	}

	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, 135*time.Second)
	defer cancel()
	var counters tvWireCounters
	var buffer [80]byte
	snapshot := time.Now()
	for ctx.Err() == nil {
		if now := time.Now(); !now.Before(snapshot) {
			fmt.Printf("WIRE %d %d %d %d %d %d %d %d\n", counters.dnsQueries, counters.dnsReplies,
				counters.tcpSYN, counters.tcpSYNACK, counters.tcpReset, counters.tcpDownBytes, counters.quicUp, counters.quicDown)
			snapshot = now.Add(time.Second)
		}
		size, err := unix.Read(fd, buffer[:])
		if err != nil {
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		counters.add(buffer[:size], address)
	}
	return nil
}
