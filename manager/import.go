package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	lua "github.com/yuin/gopher-lua"
)

//go:embed passwall2-vless.lua
var passwallParser string

var (
	uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	shortID     = regexp.MustCompile(`(?i)^([0-9a-f]{2}){0,8}$`)
	dnsLabel    = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	fiName      = regexp.MustCompile(`(?i)🇫🇮|\b(Finland|Helsinki|Tampere|Oulu|FI)\b`)
	seName      = regexp.MustCompile(`(?i)🇸🇪|\b(Sweden|Stockholm|Gothenburg|SE)\b`)
)

var queryAliases = map[string][]string{
	"security": {}, "type": {}, "flow": {}, "sni": {"serverName"}, "fp": {"fingerprint"},
	"pbk": {"publicKey"}, "sid": {"shortId"}, "spx": {"spiderX"}, "pqv": {"mldsa65Verify"},
	"headerType": {}, "encryption": {}, "packetEncoding": {"packet-encoding"},
	"allowInsecure": {"insecure"}, "support-x25519mlkem768": {}, "alpn": {},
}

type profile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Country     string `json:"country,omitempty"`
	Host        string `json:"host"`
	Port        uint16 `json:"port"`
	UUID        string `json:"uuid"`
	SNI         string `json:"sni"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
	ShortID     string `json:"shortId"`
	Flow        string `json:"flow"`
	Transport   string `json:"transport"`
	SpiderX     string `json:"spiderX,omitempty"`
	PQVerify    string `json:"pqVerify,omitempty"`
	PQHandshake bool   `json:"pqHandshake,omitempty"`
}

type importResult struct {
	profiles []profile
	received int
	rejected int
}

func canonicalQuery(query url.Values) (url.Values, bool) {
	fields := 0
	values := make(url.Values)
	for name, aliases := range queryAliases {
		var found string
		var seen bool
		for _, key := range append([]string{name}, aliases...) {
			entries, present := query[key]
			if present {
				fields++
			}
			for _, entry := range entries {
				if seen && entry != found {
					return nil, false
				}
				found, seen = entry, true
			}
		}
		if seen {
			values.Set(name, found)
		}
	}
	return values, fields == len(query)
}

func xrayLink(line string) (*url.URL, url.Values, bool) {
	if len(line) > 4096 || strings.IndexFunc(line, unicode.IsControl) >= 0 {
		return nil, nil, false
	}
	u, err := url.Parse(line)
	if err != nil || u.Scheme != "vless" || u.User == nil || !uuidPattern.MatchString(u.User.Username()) ||
		!validHost(u.Hostname()) || u.Path != "" && u.Path != "/" {
		return nil, nil, false
	}
	if _, password := u.User.Password(); password {
		return nil, nil, false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, nil, false
	}
	q, ok := canonicalQuery(query)
	if !ok || q.Get("security") != "reality" ||
		!oneOf(q.Get("type"), "", "tcp", "raw") || !oneOf(q.Get("headerType"), "", "none") ||
		!oneOf(q.Get("flow"), "", "xtls-rprx-vision", "xtls-rprx-vision-udp443") ||
		!oneOf(q.Get("encryption"), "", "none") || !oneOf(q.Get("packetEncoding"), "", "xudp") ||
		!oneOf(strings.ToLower(q.Get("allowInsecure")), "", "0", "false") || q.Get("alpn") != "" ||
		!oneOf(q.Get("support-x25519mlkem768"), "", "true") {
		return nil, nil, false
	}
	if sni := q.Get("sni"); sni != "" && !validHost(sni) {
		return nil, nil, false
	}
	if !oneOf(strings.ToLower(q.Get("fp")), "", "chrome", "firefox") || !shortID.MatchString(q.Get("sid")) {
		return nil, nil, false
	}
	if spider := q.Get("spx"); spider != "" && (!strings.HasPrefix(spider, "/") || strings.HasPrefix(spider, "//")) {
		return nil, nil, false
	}
	if pqv := q.Get("pqv"); pqv != "" && !encodedKey(pqv, 1952) {
		return nil, nil, false
	}
	key := strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimSuffix(q.Get("pbk"), "="))
	if !encodedKey(key, 32) {
		return nil, nil, false
	}
	q.Set("pbk", key)
	q.Set("fp", strings.ToLower(q.Get("fp")))
	q.Set("allowInsecure", "0")
	u.RawQuery = q.Encode()
	return u, q, true
}

func importFeed(ctx context.Context, data []byte, config settings) (importResult, error) {
	lines, err := feedLines(data)
	if err != nil {
		return importResult{}, err
	}
	state := passwallState(ctx)
	defer state.Close()
	if err := state.DoString(passwallParser); err != nil {
		return importResult{}, errFeed
	}
	result := importResult{received: len(lines)}
	seen := make(map[string]profile)
	var nameFilter *regexp.Regexp
	if config.NameFilter != "" {
		nameFilter, err = regexp.Compile(config.NameFilter)
		if err != nil {
			return importResult{}, errSettings
		}
	}
	for _, line := range lines {
		if ctx.Err() != nil {
			return importResult{}, errFeed
		}
		if !strings.HasPrefix(strings.ToLower(line), "vless://") {
			continue
		}
		p, ok := parseProfile(state, line)
		if !ok {
			result.rejected++
			continue
		}
		if slices.Contains(config.Exclude, p.ID) ||
			len(config.Countries) > 0 && !slices.Contains(config.Countries, p.Country) ||
			nameFilter != nil && !nameFilter.MatchString(p.Name) {
			continue
		}
		previous, exists := seen[p.ID]
		if !exists || preference(config, p) < preference(config, previous) ||
			preference(config, p) == preference(config, previous) && p.Name < previous.Name {
			seen[p.ID] = p
		}
	}
	for _, candidate := range seen {
		result.profiles = append(result.profiles, candidate)
	}
	if len(result.profiles) == 0 {
		return result, errEmpty
	}
	slices.SortFunc(result.profiles, func(a, b profile) int {
		if rank := preference(config, a) - preference(config, b); rank != 0 {
			return rank
		}
		return strings.Compare(a.ID, b.ID)
	})
	return result, nil
}

func passwallState(ctx context.Context) *lua.LState {
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	state.SetContext(ctx)
	lua.OpenBase(state)
	lua.OpenString(state)
	lua.OpenTable(state)
	state.SetTop(0)
	for _, name := range []string{"dofile", "loadfile", "load", "loadstring", "print", "collectgarbage"} {
		state.SetGlobal(name, lua.LNil)
	}
	return state
}

func preference(config settings, node profile) int {
	if index := slices.Index(config.Priorities, node.Country); index >= 0 {
		return index
	}
	return len(config.Priorities)
}

func parseProfile(state *lua.LState, line string) (profile, bool) {
	u, q, ok := xrayLink(line)
	if !ok {
		return profile{}, false
	}
	if err := state.CallByParam(lua.P{Fn: state.GetGlobal("import_vless"), NRet: 1, Protect: true},
		lua.LString(strings.TrimPrefix(u.String(), "vless://"))); err != nil {
		return profile{}, false
	}
	node, ok := state.Get(-1).(*lua.LTable)
	state.Pop(1)
	if !ok || node.RawGetString("reality") != lua.LString("1") || node.RawGetString("tls_allowInsecure") != lua.LString("0") {
		return profile{}, false
	}
	get := func(key string) string {
		value, _ := node.RawGetString(key).(lua.LString)
		return string(value)
	}
	port, err := strconv.ParseUint(get("port"), 10, 16)
	host := strings.ToLower(get("address"))
	if err != nil || port == 0 || !validHost(host) || host != strings.ToLower(u.Hostname()) ||
		!strings.EqualFold(get("uuid"), u.User.Username()) || get("transport") != "raw" ||
		get("tls_serverName") != q.Get("sni") || get("fingerprint") != q.Get("fp") ||
		get("flow") != q.Get("flow") || get("reality_publicKey") != q.Get("pbk") ||
		get("reality_shortId") != q.Get("sid") || get("reality_spiderX") != q.Get("spx") || get("reality_mldsa65Verify") != q.Get("pqv") {
		return profile{}, false
	}
	p := profile{
		Host: host, Port: uint16(port), UUID: strings.ToLower(get("uuid")),
		SNI: get("tls_serverName"), Fingerprint: get("fingerprint"), PublicKey: get("reality_publicKey"),
		ShortID: strings.ToLower(get("reality_shortId")), Flow: get("flow"), Transport: "raw",
		SpiderX: get("reality_spiderX"), PQVerify: get("reality_mldsa65Verify"), PQHandshake: q.Get("support-x25519mlkem768") == "true",
	}
	if p.SNI == "" {
		p.SNI = host
	}
	if p.Fingerprint == "" {
		p.Fingerprint = "chrome"
	}
	identity, _ := json.Marshal(p)
	p.ID = digest(identity)
	p.Name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, u.Fragment)
	if name := []rune(p.Name); len(name) > 256 {
		p.Name = string(name[:256])
	}
	p.Country = countryFromName(p.Name)
	return p, true
}

func countryFromName(name string) string {
	const regionalA, regionalZ = '🇦', '🇿'
	var previous rune
	for _, current := range name {
		if previous >= regionalA && previous <= regionalZ && current >= regionalA && current <= regionalZ {
			return string([]rune{'A' + previous - regionalA, 'A' + current - regionalA})
		}
		previous = current
	}
	switch {
	case fiName.MatchString(name):
		return "FI"
	case seName.MatchString(name):
		return "SE"
	}
	return ""
}

func oneOf(value string, choices ...string) bool { return slices.Contains(choices, value) }

func validHost(value string) bool {
	if net.ParseIP(value) != nil {
		return true
	}
	if len(value) > 253 || !strings.Contains(value, ".") {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func encodedKey(value string, length int) bool {
	bytes, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(bytes) == length
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
