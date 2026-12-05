package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var (
	errXrayEndpointDenied      = errors.New("xray-endpoint-denied")
	errXrayEndpointUnavailable = errors.New("xray-endpoint-unavailable")
)

type endpointLookup func(context.Context, string, string) ([]netip.Addr, error)

func resolveXrayEndpoints(ctx context.Context, host string, ipv4Only bool, lookup endpointLookup, local []netip.Prefix) ([]netip.Addr, error) {
	var addresses []netip.Addr
	if address, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{address}
	} else {
		if !validHost(host) || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
			return nil, errXrayEndpointDenied
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		// Imported names are absolute. Keep resolver search domains out of the endpoint.
		addresses, err = lookup(ctx, "ip", host+".")
		if err != nil {
			return nil, errXrayEndpointUnavailable
		}
	}
	var allowed []netip.Addr
	seen := make(map[netip.Addr]bool)
	for _, address := range addresses {
		if !allowedXrayAddress(address, local) {
			return nil, errXrayEndpointDenied
		}
		address = address.Unmap()
		if (!ipv4Only || address.Is4()) && !seen[address] {
			seen[address] = true
			allowed = append(allowed, address)
		}
	}
	if len(allowed) == 0 {
		return nil, errXrayEndpointUnavailable
	}
	return allowed, nil
}

func checkXrayEndpointRoute(ctx context.Context, address netip.Addr, outboundInterface string) error {
	local, err := localPrefixes()
	if err != nil {
		return errXrayEndpointUnavailable
	}
	if !allowedXrayAddress(address, local) {
		return errXrayEndpointDenied
	}
	if runtime.GOOS != "linux" || outboundInterface == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	family := "-4"
	if address.Is6() {
		family = "-6"
	}
	// Passing oif here can synthesize an on-link route. Require the current
	// routing policy to select the same device that Xray will bind to.
	data, err := exec.CommandContext(ctx, "ip", "-j", family, "route", "get", address.String()).Output()
	if err != nil {
		return errXrayEndpointUnavailable
	}
	var routes []struct {
		Device string `json:"dev"`
		Type   string `json:"type"`
	}
	if json.Unmarshal(data, &routes) != nil || len(routes) != 1 {
		return errXrayEndpointUnavailable
	}
	route := routes[0]
	if route.Device != outboundInterface || route.Type != "" && route.Type != "unicast" {
		return errXrayEndpointDenied
	}
	return nil
}

func allowedXrayAddress(address netip.Addr, local []netip.Prefix) bool {
	if !publicRemoteAddress(address) {
		return false
	}
	address = address.Unmap()
	for _, prefix := range local {
		if prefix.Addr().Unmap() == address || prefix.Contains(address) {
			return false
		}
	}
	return true
}
