package main

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

const (
	tunnelGuardFile = "tunnel-protection.json"
	previewPortMin  = 22000
	previewPortMax  = 29000
)

var guardTableID = regexp.MustCompile(`^[0-9a-f]{24}$`)
var guardInterface = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)

type savedTunnelGuard struct {
	ID         string         `json:"id"`
	Revision   uint32         `json:"revision"`
	LAN        string         `json:"lan"`
	Subnet     netip.Prefix   `json:"subnet"`
	Source     tunnelSource   `json:"source"`
	AllTargets bool           `json:"allTargets"`
	DomainDNS  bool           `json:"domainDNS,omitempty"`
	IPv4       []netip.Prefix `json:"ipv4,omitempty"`
	IPv6       []netip.Prefix `json:"ipv6,omitempty"`
	DNS        *savedGuardDNS `json:"dns,omitempty"`
}

type savedGuardDNS struct {
	Gateway  netip.Addr `json:"gateway"`
	BasePort int        `json:"basePort"`
	Domains  []string   `json:"domains"`
}

func (d savedGuardDNS) valid(subnet netip.Prefix) bool {
	if !d.Gateway.Is4() || !subnet.Contains(d.Gateway) ||
		d.BasePort < previewPortMin || d.BasePort >= previewPortMax || len(d.Domains) == 0 {
		return false
	}
	for _, name := range d.Domains {
		normalized, ok := tunnelDestination(name)
		if !ok || normalized != name || tunnelAddressPrefix(name).IsValid() {
			return false
		}
	}
	return true
}

func (g *savedTunnelGuard) valid() bool {
	if !guardTableID.MatchString(g.ID) || g.Revision == 0 || !guardInterface.MatchString(g.LAN) ||
		!g.Subnet.IsValid() || !g.Subnet.Addr().Is4() || g.Subnet != g.Subnet.Masked() ||
		!normalizeTunnelSource(&g.Source) || g.AllTargets != (len(g.IPv4) == 0 && !g.DomainDNS) ||
		g.DomainDNS && g.Subnet.Overlaps(domainAliasPool) {
		return false
	}
	if g.DNS != nil && (!g.DomainDNS || !g.DNS.valid(g.Subnet)) {
		return false
	}
	return validGuardPrefixes(g.IPv4, 32) && validGuardPrefixes(g.IPv6, 128)
}

func validGuardPrefixes(prefixes []netip.Prefix, bitLen int) bool {
	for _, prefix := range prefixes {
		if prefix.Addr().BitLen() != bitLen || prefix.Addr().Is4In6() || prefix.Bits() <= 0 || prefix != prefix.Masked() {
			return false
		}
	}
	return true
}

// The inet table is owned by this guard. nft applies the batch atomically.
// TPROXY traffic is delivered locally, leaving only direct forwarding for this hook.
func (g savedTunnelGuard) rules(remove bool) string {
	table := "inet glinet_reality_" + g.ID
	var rules strings.Builder
	fmt.Fprintln(&rules, "add table", table)
	fmt.Fprintln(&rules, "delete table", table)
	if remove {
		return rules.String()
	}
	fmt.Fprintln(&rules, "add table", table)
	fmt.Fprintf(&rules, "add chain %s forward { type filter hook forward priority -10; policy accept; }\n", table)
	source := fmt.Sprintf("iifname %q", g.LAN)
	if g.Source.Mode != "all" {
		operator := ""
		if g.Source.Mode == "exclude" {
			operator = "!= "
		}
		source += " ether saddr " + operator + "{ " + strings.Join(g.Source.Devices, ", ") + " }"
	}
	forward := fmt.Sprintf("add rule %s forward %s oifname != %q", table, source, g.LAN)
	if g.AllTargets || g.DomainDNS {
		fmt.Fprintf(&rules, "add chain %s input { type filter hook input priority -10; policy accept; }\n", table)
		fmt.Fprintf(&rules, "add rule %s input %s tcp dport 53 drop\n", table, source)
		fmt.Fprintf(&rules, "add rule %s input %s udp dport 53 drop\n", table, source)
	}
	if g.DNS != nil {
		// The separate legacy redirect applies only to original LAN DNS traffic.
		// Keep the resolver's dedicated port off other interfaces even during a fw3 reload.
		fmt.Fprintf(&rules, "add rule %s input iifname != { \"lo\", %q } tcp dport %d drop\n", table, g.LAN, g.DNS.BasePort+3)
		fmt.Fprintf(&rules, "add rule %s input iifname != { \"lo\", %q } udp dport %d drop\n", table, g.LAN, g.DNS.BasePort+3)
	}
	if g.AllTargets {
		fmt.Fprintf(&rules, "%s ip daddr != %s drop\n", forward, g.Subnet)
		fmt.Fprintf(&rules, "%s meta nfproto ipv6 drop\n", forward)
		return rules.String()
	}
	ipv4 := g.IPv4
	if g.DomainDNS {
		ipv4 = append([]netip.Prefix{domainAliasPool}, ipv4...)
	}
	writeGuardSet(&rules, table, "protected4", "ipv4_addr", ipv4)
	fmt.Fprintf(&rules, "%s ip daddr != %s ip daddr @protected4 drop\n", forward, g.Subnet)
	// The packaged tunnel handles IPv4. Enforce explicit IPv6 destinations
	// with the same source scope while leaving other IPv6 forwarding alone.
	if len(g.IPv6) != 0 {
		writeGuardSet(&rules, table, "protected6", "ipv6_addr", g.IPv6)
		fmt.Fprintf(&rules, "%s ip6 daddr @protected6 drop\n", forward)
	}
	return rules.String()
}

func writeGuardSet(rules *strings.Builder, table, name, addrType string, prefixes []netip.Prefix) {
	values := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		values = append(values, prefix.String())
	}
	fmt.Fprintf(rules, "add set %s %s { type %s; flags interval; auto-merge; }\n", table, name, addrType)
	fmt.Fprintf(rules, "flush set %s %s\n", table, name)
	fmt.Fprintf(rules, "add element %s %s { %s }\n", table, name, strings.Join(values, ", "))
}
