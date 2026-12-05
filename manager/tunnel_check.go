package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"path/filepath"
	"sync"
	"time"
)

var (
	errTunnelNotConfigured = errors.New("tunnel-not-configured")
	errTunnelCheckBusy     = errors.New("tunnel-check-in-progress")
	errNoValidTunnel       = errors.New("no-valid-tunnel-profile")
	errNoReachableTunnel   = errors.New("no-reachable-tunnel-profile")
	tunnelCheckLock        sync.Mutex
)

type tunnelAttempt struct {
	Priority        int    `json:"priority"`
	State           string `json:"state"`
	Error           string `json:"error,omitempty"`
	HTTPSStatus     int    `json:"httpsStatus,omitempty"`
	HTTPSResponseMs int64  `json:"httpsResponseMs,omitempty"`
}

type tunnelReadiness struct {
	Revision   uint32          `json:"revision"`
	Profiles   int             `json:"profiles"`
	Selected   int             `json:"selected,omitempty"`
	Mode       string          `json:"mode"`
	Devices    int             `json:"devices"`
	Lists      int             `json:"lists"`
	Domains    int             `json:"domains"`
	IPv4       int             `json:"ipv4"`
	IPv6       int             `json:"ipv6"`
	AllTargets bool            `json:"allTargets,omitempty"`
	Attempts   []tunnelAttempt `json:"attempts"`
}

func summarizeTunnelPlan(plan tunnelPlan) tunnelReadiness {
	policy := compileTunnelPolicy(plan)
	stats := tunnelReadiness{
		Revision: plan.Revision, Profiles: len(plan.Profiles), Mode: plan.Source.Mode,
		Devices: len(plan.Source.Devices), Attempts: []tunnelAttempt{},
		Domains: len(policy.Domains), IPv4: len(policy.IPv4), IPv6: len(policy.IPv6),
		AllTargets: policy.AllTargets,
	}
	for _, list := range plan.Lists {
		if list.Enabled {
			stats.Lists++
		}
	}
	return stats
}

type tunnelCandidateCheck func(context.Context, profile) (summary, error)

func (s store) runTunnelCheck(ctx context.Context, stopAfterSuccess bool, check tunnelCandidateCheck) (summary, error) {
	plan, err := s.loadTunnelPlan()
	if err != nil {
		return summary{}, err
	}
	if plan.Revision == 0 {
		return summary{}, errTunnelNotConfigured
	}
	lists, err := s.effectiveDestinationLists(ctx, plan)
	if err != nil {
		return summary{}, err
	}
	plan.Lists = lists
	report := summarizeTunnelPlan(plan)
	result := summary{Tunnel: &report}
	passed := false
	for index, candidate := range s.resolveTunnelProfiles(plan.Profiles) {
		if ctx.Err() != nil {
			return result, errProbeTimeout
		}
		attempt := tunnelAttempt{Priority: index + 1, State: "checked"}
		if candidate.err != nil {
			attempt.State = "unavailable"
			attempt.Error = publicError(candidate.err)
			report.Attempts = append(report.Attempts, attempt)
			continue
		}
		outcome, err := check(ctx, candidate.profile)
		if ctx.Err() != nil {
			err = errProbeTimeout
		}
		attempt.HTTPSStatus = outcome.HTTPSStatus
		attempt.HTTPSResponseMs = outcome.HTTPSResponseMs
		if err != nil {
			attempt.State = "failed"
			attempt.Error = publicError(err)
			report.Attempts = append(report.Attempts, attempt)
			if ctx.Err() != nil || errors.Is(err, errXrayUnavailable) || errors.Is(err, errSocksUnavailable) || errors.Is(err, errSettings) {
				return result, err
			}
			continue
		}
		report.Attempts = append(report.Attempts, attempt)
		passed = true
		if stopAfterSuccess {
			report.Selected = attempt.Priority
			result.State = "tunnel-https-passed"
			return result, nil
		}
	}
	if ctx.Err() != nil {
		return result, errProbeTimeout
	}
	if !passed {
		if stopAfterSuccess {
			return result, errNoReachableTunnel
		}
		return result, errNoValidTunnel
	}
	result.State = "tunnel-config-valid"
	for _, attempt := range report.Attempts {
		if attempt.Error != "" {
			result.State = "tunnel-config-partial"
			break
		}
	}
	return result, nil
}

func (s store) probeSavedTunnel(ctx context.Context, binary, outboundInterface, target string) (summary, error) {
	if !filepath.IsAbs(binary) || target != "status" && target != "youtube" {
		return summary{}, errSettings
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return s.runTunnelCheck(ctx, true, func(ctx context.Context, node profile) (summary, error) {
		return probeXray(ctx, binary, node, outboundInterface, target)
	})
}

func (s store) checkSavedTunnel(ctx context.Context, binary string) (summary, error) {
	if !filepath.IsAbs(binary) {
		return summary{}, errSettings
	}
	if !tunnelCheckLock.TryLock() {
		return summary{}, errTunnelCheckBusy
	}
	defer tunnelCheckLock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.runTunnelCheck(ctx, false, func(ctx context.Context, node profile) (summary, error) {
		config, err := transparentCheckConfig(ctx, node)
		if err != nil {
			return summary{}, err
		}
		defer clear(config)
		return summary{}, testXrayConfig(ctx, binary, config)
	})
}

func transparentCheckConfig(ctx context.Context, node profile) ([]byte, error) {
	// Xray -test never binds these addresses.
	return transparentXrayConfig(ctx, node, [2]string{"127.0.0.1", "::1"}, [2]int{15444, 15445})
}

func transparentXrayConfig(ctx context.Context, node profile, addresses [2]string, ports [2]int) ([]byte, error) {
	return lanXrayConfig(ctx, node, addresses, ports, 0, netip.AddrPort{})
}

func lanXrayConfig(ctx context.Context, node profile, addresses [2]string, ports [2]int, dnsPort uint16, dnsUpstream netip.AddrPort) ([]byte, error) {
	outbound, err := realityOutbound(ctx, node, "")
	if err != nil {
		return nil, err
	}
	inbounds := make([]map[string]any, 0, 3)
	for index, listen := range addresses {
		inbounds = append(inbounds, map[string]any{
			"listen": listen, "port": ports[index], "protocol": "tunnel",
			"settings":       map[string]any{"allowedNetwork": "tcp,udp", "followRedirect": true},
			"streamSettings": map[string]any{"sockopt": map[string]any{"tproxy": "tproxy"}},
		})
	}
	if dnsPort != 0 {
		if !dnsUpstream.IsValid() || dnsUpstream.Port() == 0 || dnsUpstream.Addr().Zone() != "" ||
			int(dnsPort) == ports[0] || int(dnsPort) == ports[1] {
			return nil, errXrayConfig
		}
		inbounds = append(inbounds, map[string]any{
			"listen": "127.0.0.1", "port": dnsPort, "protocol": "tunnel",
			"settings": map[string]any{
				"allowedNetwork": "tcp,udp", "rewriteAddress": dnsUpstream.Addr().String(), "rewritePort": dnsUpstream.Port(),
			},
		})
	}
	config := map[string]any{"inbounds": inbounds, "outbounds": []map[string]any{outbound}}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, errXrayConfig
	}
	return data, nil
}
