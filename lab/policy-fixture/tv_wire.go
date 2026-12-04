package main

import (
	"encoding/binary"

	"golang.org/x/net/bpf"
)

func tvHeaderFilter(address uint32) []bpf.Instruction {
	// Match one client on either side of the IPv4 header. Return only the
	// network header and the fixed TCP or UDP header, without packet payload.
	return []bpf.Instruction{
		bpf.LoadAbsolute{Off: 12, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: address, SkipTrue: 2},
		bpf.LoadAbsolute{Off: 16, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: address, SkipTrue: 11},
		bpf.LoadAbsolute{Off: 9, Size: 1},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: 6, SkipTrue: 5},
		bpf.JumpIf{Cond: bpf.JumpNotEqual, Val: 17, SkipTrue: 8},
		bpf.LoadMemShift{Off: 0},
		bpf.TXA{},
		bpf.ALUOpConstant{Op: bpf.ALUOpAdd, Val: 8},
		bpf.RetA{},
		bpf.LoadMemShift{Off: 0},
		bpf.TXA{},
		bpf.ALUOpConstant{Op: bpf.ALUOpAdd, Val: 20},
		bpf.RetA{},
		bpf.RetConstant{},
	}
}

type tvWireCounters struct {
	dnsQueries, dnsReplies, tcpSYN, tcpSYNACK, tcpReset, tcpDownBytes, quicUp, quicDown uint64
}

func (c *tvWireCounters) add(header []byte, address uint32) {
	if len(header) < 20 || header[0]>>4 != 4 || binary.BigEndian.Uint16(header[6:8])&0x3fff != 0 {
		return
	}
	ipLength := int(header[0]&15) * 4
	totalLength := int(binary.BigEndian.Uint16(header[2:4]))
	if ipLength < 20 || len(header) < ipLength+8 || totalLength < ipLength+8 {
		return
	}
	up := binary.BigEndian.Uint32(header[12:16]) == address
	down := binary.BigEndian.Uint32(header[16:20]) == address
	if up == down {
		return
	}
	packet := header[ipLength:]
	source := binary.BigEndian.Uint16(packet[:2])
	destination := binary.BigEndian.Uint16(packet[2:4])
	switch header[9] {
	case 17:
		switch {
		case up && destination == 53:
			c.dnsQueries++
		case down && source == 53:
			c.dnsReplies++
		case up && destination == 443:
			c.quicUp++
		case down && source == 443:
			c.quicDown++
		}
	case 6:
		if len(packet) < 20 {
			return
		}
		if source == 53 || destination == 53 {
			packetData := totalLength - ipLength - int(packet[12]>>4)*4
			if packetData > 0 && up && destination == 53 {
				c.dnsQueries++
			}
			if packetData > 0 && down && source == 53 {
				c.dnsReplies++
			}
			return
		}
		flags := packet[13]
		if up && flags&0x12 == 0x02 {
			c.tcpSYN++
		}
		if down {
			if flags&0x12 == 0x12 {
				c.tcpSYNACK++
			}
			if flags&0x04 != 0 {
				c.tcpReset++
			}
			if data := totalLength - ipLength - int(packet[12]>>4)*4; data > 0 {
				c.tcpDownBytes += uint64(data)
			}
		}
	}
}
