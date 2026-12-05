package main

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DNS aliases are reserved for the plugin. Real addresses returned for other
// names (including addresses shared by a CDN) must never be added to this pool.
var domainAliasPool = netip.MustParsePrefix("198.18.0.0/15")

func writePolicyInputs(work string, policy tunnelPolicy, config []byte) error {
	if err := writePolicyLists(work, policy); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(work, "xray.json"), config, 0600)
}

func writePolicyLists(work string, policy tunnelPolicy) error {
	source := append([]string{policy.Source.Mode}, policy.Source.Devices...)
	var destinations strings.Builder
	for _, domain := range policy.Domains {
		fmt.Fprintln(&destinations, "domain", domain)
	}
	for _, prefix := range policy.IPv4 {
		fmt.Fprintln(&destinations, "ipv4", prefix)
	}
	for _, prefix := range policy.IPv6 {
		fmt.Fprintln(&destinations, "ipv6", prefix)
	}
	for name, content := range map[string][]byte{
		"source":       []byte(strings.Join(source, "\n") + "\n"),
		"destinations": []byte(destinations.String()),
	} {
		if err := os.WriteFile(filepath.Join(work, name), content, 0600); err != nil {
			return err
		}
	}
	if policy.AllTargets {
		return os.WriteFile(filepath.Join(work, "target-mode"), []byte("all\n"), 0600)
	}
	return nil
}

type tunnelPolicy struct {
	Revision         uint32         `json:"revision"`
	Source           tunnelSource   `json:"source"`
	Domains          []string       `json:"domains"`
	IPv4             []netip.Prefix `json:"ipv4"`
	IPv6             []netip.Prefix `json:"ipv6"`
	AllowFallback    bool           `json:"-"`
	AllTargets       bool           `json:"allTargets,omitempty"`
	protectedLAN     string
	protectedNet     string
	protectedGateway string
	guardDNSBase     int
}

func validateProtectedPolicy(policy tunnelPolicy) error {
	if !policy.AllTargets && len(policy.IPv4) == 0 && len(policy.Domains) == 0 {
		if len(policy.IPv6) != 0 {
			return errTunnelIPv6Protection
		}
		return errTunnelSettings
	}
	return nil
}

func effectiveTunnelPolicy(ctx context.Context, s store, plan tunnelPlan) (tunnelPolicy, error) {
	lists, err := s.effectiveDestinationLists(ctx, plan)
	if err != nil {
		return tunnelPolicy{}, err
	}
	plan.Lists = lists
	return compileTunnelPolicy(plan), nil
}

// compileTunnelPolicy receives a validated plan. It exports only the effective
// packet policy, without subscription references or endpoint credentials.
func compileTunnelPolicy(plan tunnelPlan) tunnelPolicy {
	policy := tunnelPolicy{
		Revision:   plan.Revision,
		Source:     tunnelSource{Mode: plan.Source.Mode, Devices: slices.Clone(plan.Source.Devices)},
		Domains:    []string{},
		IPv4:       []netip.Prefix{},
		IPv6:       []netip.Prefix{},
		AllTargets: plan.AllTargets,
	}
	if policy.AllTargets {
		return policy
	}
	domains := make(map[string]bool)
	prefixes := make(map[netip.Prefix]bool)
	for _, list := range plan.Lists {
		if !list.Enabled {
			continue
		}
		for value := range strings.SplitSeq(list.Destinations, "\n") {
			prefix := tunnelAddressPrefix(value)
			if !prefix.IsValid() {
				if !domains[value] {
					domains[value] = true
					policy.Domains = append(policy.Domains, value)
				}
				continue
			}
			if prefixes[prefix] {
				continue
			}
			prefixes[prefix] = true
			if prefix.Addr().Is4() {
				policy.IPv4 = append(policy.IPv4, prefix)
			} else {
				policy.IPv6 = append(policy.IPv6, prefix)
			}
		}
	}
	return policy
}

func tunnelAddressPrefix(value string) netip.Prefix {
	if addr, err := netip.ParseAddr(value); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen())
	}
	prefix, _ := netip.ParsePrefix(value)
	return prefix.Masked()
}

func (s store) compileSavedTunnelPolicy(ctx context.Context) (summary, error) {
	plan, err := s.loadTunnelPlan()
	if err != nil {
		return summary{}, err
	}
	if plan.Revision == 0 {
		return summary{}, errTunnelNotConfigured
	}
	policy, err := effectiveTunnelPolicy(ctx, s, plan)
	if err != nil {
		return summary{}, err
	}
	return summary{State: "tunnel-policy-compiled", Policy: &policy}, nil
}
