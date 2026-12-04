package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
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
