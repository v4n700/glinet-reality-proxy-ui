package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

//go:embed passwall2-xray.lua
var passwallOutbound string

var (
	errProfileMissing  = errors.New("profile-not-found")
	errXrayConfig      = errors.New("xray-config-rejected")
	errXrayUnavailable = errors.New("xray-unavailable")
)

const packagedXray = "/usr/libexec/glinet-reality/xray"

type previewResolver struct {
	Address string `json:"address"`
	Host    string `json:"host"`
}

func previewXrayConfig(ctx context.Context, node profile, wan string, proxyPort int, resolver previewResolver, policy tunnelPolicy) ([]byte, error) {
	if node.Flow == "xtls-rprx-vision" {
		node.Flow = "xtls-rprx-vision-udp443"
	}
	outbound, err := realityOutbound(ctx, node, wan)
	if err != nil {
		return nil, err
	}
	inbounds := []map[string]any{
		{
			"tag": "lan", "listen": "127.0.0.1", "port": proxyPort, "protocol": "tunnel",
			"settings":       map[string]any{"allowedNetwork": "tcp,udp", "followRedirect": true},
			"streamSettings": map[string]any{"sockopt": map[string]string{"tproxy": "tproxy"}},
		},
		{
			"tag": "doh", "listen": "127.0.0.1", "port": proxyPort + 2, "protocol": "tunnel",
			"settings": map[string]any{"allowedNetwork": "udp", "rewriteAddress": resolver.Address, "rewritePort": 443},
		},
	}
	config := map[string]any{
		"log":      map[string]string{"access": "none", "loglevel": "error"},
		"inbounds": inbounds, "outbounds": []map[string]any{outbound},
	}
	if len(policy.Domains) != 0 {
		configureDomainDNS(config, inbounds, outbound, proxyPort, policy)
	}
	return json.Marshal(config)
}

func configureDomainDNS(config map[string]any, inbounds []map[string]any, outbound map[string]any, port int, policy tunnelPolicy) {
	domains := make([]string, 0, len(policy.Domains))
	for _, name := range policy.Domains {
		if suffix, wildcard := strings.CutPrefix(name, "*."); wildcard {
			domains = append(domains, `regexp:^.+\.`+regexp.QuoteMeta(suffix)+"$")
		} else {
			domains = append(domains, "domain:"+name)
		}
	}
	inbounds[0]["sniffing"] = map[string]any{
		"enabled": true, "metadataOnly": true, "destOverride": []string{"fakedns"},
	}
	config["inbounds"] = append(inbounds, map[string]any{
		"tag": "domain-dns", "listen": "127.0.0.1", "port": port + 4, "protocol": "tunnel",
		"settings": map[string]any{"allowedNetwork": "tcp,udp", "rewriteAddress": "127.0.0.1", "rewritePort": 53},
	})
	outbound["tag"] = "reality"
	config["outbounds"] = []map[string]any{
		{"tag": "block", "protocol": "blackhole"},
		outbound,
		{"tag": "domain-resolver", "protocol": "dns", "settings": map[string]any{
			"rules": []map[string]any{
				{"action": "hijack", "qType": "1", "domain": domains},
				// Return NODATA for AAAA, HTTPS and SVCB. An IP hint would bypass the alias.
				{"action": "return", "rCode": 0},
			},
		}},
	}
	config["dns"] = map[string]any{
		"queryStrategy": "UseIPv4", "servers": []string{"fakedns"},
	}
	config["fakedns"] = map[string]any{"ipPool": domainAliasPool.String(), "poolSize": 65535}
	rules := []map[string]any{
		{"inboundTag": []string{"domain-dns"}, "outboundTag": "domain-resolver"},
		{"inboundTag": []string{"doh"}, "outboundTag": "reality"},
		{"inboundTag": []string{"lan"}, "domain": domains, "outboundTag": "reality"},
		// In-memory mappings can disappear on restart. Never send a stale alias via VPN.
		{"inboundTag": []string{"lan"}, "ip": []string{domainAliasPool.String()}, "outboundTag": "block"},
	}
	if len(policy.IPv4) != 0 {
		prefixes := make([]string, 0, len(policy.IPv4))
		for _, prefix := range policy.IPv4 {
			prefixes = append(prefixes, prefix.String())
		}
		rules = append(rules, map[string]any{"inboundTag": []string{"lan"}, "ip": prefixes, "outboundTag": "reality"})
	}
	config["routing"] = map[string]any{"domainStrategy": "AsIs", "rules": rules}
}

func (s store) checkXray(ctx context.Context, id, profileID, binary string) (summary, error) {
	if !filepath.IsAbs(binary) {
		return summary{}, errSettings
	}
	selected, err := s.savedProfile(id, profileID)
	if err != nil {
		return summary{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	config, err := xrayConfig(ctx, selected, nil, "")
	if err != nil {
		return summary{}, err
	}
	defer clear(config)
	if err := testXrayConfig(ctx, binary, config); err != nil {
		return summary{}, err
	}
	return summary{ID: id, State: "xray-config-valid"}, nil
}

func testXrayConfig(ctx context.Context, binary string, config []byte) error {
	cmd := exec.CommandContext(ctx, binary, "run", "-test", "-c", "stdin:")
	cmd.Stdin = bytes.NewReader(config)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if ctx.Err() == nil && errors.As(err, &exit) {
			return errXrayConfig
		}
		return errXrayUnavailable
	}
	return nil
}

func (s store) savedProfile(id, profileID string) (profile, error) {
	if !validHash.MatchString(profileID) {
		return profile{}, errSettings
	}
	sub, lock, err := s.open(id, false)
	if err != nil {
		return profile{}, err
	}
	defer lock.Unlock()
	if sub.profiles.Current != nil {
		for _, node := range sub.profiles.Current.Profiles {
			if node.ID == profileID {
				return node, nil
			}
		}
	}
	return profile{}, errProfileMissing
}

type socksInbound struct {
	Listen   string        `json:"listen"`
	Port     int           `json:"port"`
	Protocol string        `json:"protocol"`
	Settings socksSettings `json:"settings"`
}

type socksSettings struct {
	Auth     string         `json:"auth"`
	Accounts []socksAccount `json:"accounts"`
}

type socksAccount struct {
	User string `json:"user"`
	Pass string `json:"pass"`
}

func xrayConfig(ctx context.Context, node profile, inbounds []socksInbound, outboundInterface string) ([]byte, error) {
	outbound, err := realityOutbound(ctx, node, outboundInterface)
	if err != nil {
		return nil, err
	}
	config := struct {
		Inbounds  []socksInbound   `json:"inbounds,omitempty"`
		Outbounds []map[string]any `json:"outbounds"`
	}{Inbounds: inbounds, Outbounds: []map[string]any{outbound}}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, errXrayConfig
	}
	return data, nil
}

func realityOutbound(ctx context.Context, node profile, outboundInterface string) (map[string]any, error) {
	state := passwallState(ctx)
	defer state.Close()
	if err := state.DoString(passwallOutbound); err != nil {
		return nil, errXrayConfig
	}
	fields := map[string]string{
		".name": "reality", "type": "Xray", "protocol": "vless", "transport": "raw", "tls": "1", "reality": "1",
		"address": node.Host, "port": strconv.FormatUint(uint64(node.Port), 10), "uuid": node.UUID, "flow": node.Flow,
		"tls_serverName": node.SNI, "fingerprint": node.Fingerprint, "reality_publicKey": node.PublicKey, "reality_shortId": node.ShortID,
	}
	if node.SpiderX != "" {
		fields["reality_spiderX"] = node.SpiderX
	}
	if node.PQVerify != "" {
		fields["use_mldsa65Verify"], fields["reality_mldsa65Verify"] = "1", node.PQVerify
	}
	values := state.NewTable()
	for key, value := range fields {
		state.SetField(values, key, lua.LString(value))
	}
	err := state.CallByParam(lua.P{Fn: state.GetGlobal("gen_outbound"), NRet: 1, Protect: true},
		lua.LString("isolated"), values, lua.LString("reality"))
	if err != nil {
		return nil, errXrayConfig
	}
	outbound, ok := state.Get(-1).(*lua.LTable)
	if !ok {
		return nil, errXrayConfig
	}
	for _, field := range []string{"_id", "_flag", "_flag_proxy_tag"} {
		state.SetField(outbound, field, lua.LNil)
	}
	stream, ok := state.GetField(outbound, "streamSettings").(*lua.LTable)
	if !ok {
		return nil, errXrayConfig
	}
	options, _ := state.GetField(stream, "sockopt").(*lua.LTable)
	if options == nil && outboundInterface != "" {
		options = state.NewTable()
		state.SetField(stream, "sockopt", options)
	}
	if options != nil {
		state.SetField(options, "mark", lua.LNil)
		if outboundInterface != "" {
			state.SetField(options, "interface", lua.LString(outboundInterface))
		}
	}
	return outboundObject(outbound), nil
}

func outboundObject(table *lua.LTable) map[string]any {
	result := make(map[string]any)
	table.ForEach(func(key, value lua.LValue) {
		switch v := value.(type) {
		case lua.LString:
			result[key.String()] = string(v)
		case lua.LNumber:
			result[key.String()] = float64(v)
		case lua.LBool:
			result[key.String()] = bool(v)
		case *lua.LTable:
			result[key.String()] = outboundObject(v)
		}
	})
	return result
}
