package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
)

const maxSplitList = 1 << 20

type splitDestination struct {
	kind  string
	value string
}

func parseSplitList(input io.Reader) ([]splitDestination, error) {
	contents, err := io.ReadAll(io.LimitReader(input, maxSplitList+1))
	if err != nil || len(contents) > maxSplitList {
		return nil, errors.New("could not read bounded route list")
	}
	var destinations []splitDestination
	seen := make(map[splitDestination]bool)
	reader := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(string(contents), "\ufeff")))
	for line := 1; reader.Scan(); line++ {
		before, _, _ := strings.Cut(reader.Text(), "#")
		value := strings.TrimSpace(before)
		if value == "" {
			continue
		}
		destination, valid := parseSplitDestination(value)
		if !valid {
			return nil, fmt.Errorf("invalid route destination on line %d", line)
		}
		if !seen[destination] {
			destinations = append(destinations, destination)
			seen[destination] = true
		}
	}
	if reader.Err() != nil || len(destinations) == 0 {
		return nil, errors.New("route list is empty or unreadable")
	}
	return destinations, nil
}

func parseSplitDestination(value string) (splitDestination, bool) {
	prefix, prefixErr := netip.ParsePrefix(value)
	if address, err := netip.ParseAddr(value); err == nil {
		if address.Zone() != "" {
			return splitDestination{}, false
		}
		prefix, prefixErr = netip.PrefixFrom(address, address.BitLen()), nil
	}
	if prefixErr == nil {
		address := prefix.Addr()
		if address.Zone() != "" || address.Is4In6() || prefix.Bits() == 0 {
			return splitDestination{}, false
		}
		kind := "ipv6"
		if address.Is4() {
			kind = "ipv4"
		}
		return splitDestination{kind, prefix.Masked().String()}, true
	}

	domain := strings.ToLower(strings.TrimSuffix(value, "."))
	name := strings.TrimPrefix(domain, "*.")
	if !strings.Contains(name, ".") || len(name) > 253 || strings.Trim(name, "0123456789.") == "" {
		return splitDestination{}, false
	}
	for label := range strings.SplitSeq(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return splitDestination{}, false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return splitDestination{}, false
			}
		}
	}
	return splitDestination{"domain", domain}, true
}

func writeSplitList(input io.Reader, output io.Writer) error {
	destinations, err := parseSplitList(input)
	if err != nil {
		return err
	}
	for _, destination := range destinations {
		if _, err := fmt.Fprintf(output, "%s %s\n", destination.kind, destination.value); err != nil {
			return err
		}
	}
	return nil
}
