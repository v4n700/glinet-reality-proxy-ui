package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

var (
	errPrimaryDestinations = errors.New("primary-destinations-unavailable")
	errDestinationList     = errors.New("invalid-destination-list")
	errDestinationReview   = errors.New("destination-list-review-required")
)

type destinationReview struct {
	Snapshot string   `json:"snapshot"`
	Added    []string `json:"added,omitempty"`
	Removed  []string `json:"removed,omitempty"`
}

func destinationSnapshot(revision uint32, address, text string) string {
	input := fmt.Sprintf("%d\n%s\n%s", revision, address, text)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(input)))
}

func destinationDifference(before, after string) []string {
	known := make(map[string]bool)
	for line := range strings.SplitSeq(before, "\n") {
		known[line] = true
	}
	var diff []string
	for line := range strings.SplitSeq(after, "\n") {
		if line != "" && !known[line] {
			diff = append(diff, line)
		}
	}
	return diff
}

func (s store) fetchDestinationURL(ctx context.Context, address string) (string, error) {
	if _, err := sourceURL(address); err != nil {
		return "", err
	}
	fetch := s.get
	if fetch == nil {
		fetch = fetchFeed
	}
	data, err := fetch(ctx, address)
	if err != nil {
		return "", err
	}
	text := string(data)
	clear(data)
	if !normalizeDestinations(&text) {
		return "", errDestinationList
	}
	return text, nil
}

func (s store) effectiveDestinationLists(ctx context.Context, plan tunnelPlan) ([]destinationList, error) {
	if plan.AllTargets {
		return nil, nil
	}
	switch plan.DestinationMode {
	case "primary":
		read := s.primaryList
		if read == nil {
			read = primaryTunnelDestinations
		}
		text, err := read(ctx)
		if err != nil || !normalizeDestinations(&text) {
			return nil, errPrimaryDestinations
		}
		return []destinationList{{Name: "Primary Tunnel", Enabled: true, Destinations: text}}, nil
	case "url":
		text := plan.urlDestinations
		if !plan.URLConfigured || text == "" {
			return nil, errTunnelSettings
		}
		return []destinationList{{Name: "Subscription URL", Enabled: true, Destinations: text}}, nil
	default:
		return plan.Lists, nil
	}
}

func primaryTunnelDestinations(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ubus", "-t", "5", "call", "gl-session", "call",
		`{"module":"vpn-client","func":"get_tunnel","params":{}}`)
	output, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return "", errPrimaryDestinations
	}
	data, err := readBounded(output, maxFeed)
	if err != nil {
		_ = cmd.Process.Kill()
	}
	if waitErr := cmd.Wait(); err != nil || waitErr != nil {
		return "", errPrimaryDestinations
	}
	defer clear(data)
	return decodePrimaryDestinations(data)
}

func decodePrimaryDestinations(data []byte) (string, error) {
	type tunnel struct {
		To struct {
			Type       string `json:"type"`
			DomainList string `json:"domain_list"`
		} `json:"to"`
	}
	var response struct {
		Tunnels []tunnel `json:"tunnels"`
		Result  *struct {
			Tunnels []tunnel `json:"tunnels"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &response) != nil {
		return "", errPrimaryDestinations
	}
	tunnels := response.Tunnels
	if response.Result != nil {
		tunnels = response.Result.Tunnels
	}
	// VPN Dashboard displays get_tunnel.tunnels in order and assigns priority index+1.
	if len(tunnels) == 0 || tunnels[0].To.Type != "domain" || strings.TrimSpace(tunnels[0].To.DomainList) == "" {
		return "", errPrimaryDestinations
	}
	return tunnels[0].To.DomainList, nil
}
