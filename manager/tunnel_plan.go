package main

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gofrs/flock"
)

var (
	errTunnelSettings = errors.New("invalid-tunnel-settings")
	errTunnelConflict = errors.New("tunnel-settings-changed")
	errTunnelProfile  = errors.New("tunnel-profile-unavailable")
)

type tunnelProfile struct {
	Subscription string `json:"subscription"`
	ID           string `json:"id"`
}

type tunnelSource struct {
	Mode    string   `json:"mode"`
	Devices []string `json:"devices,omitempty"`
}

type destinationList struct {
	Name         string `json:"name"`
	Enabled      bool   `json:"enabled"`
	Destinations string `json:"destinations"`
}

type tunnelPlan struct {
	Revision        uint32            `json:"revision"`
	Profiles        []tunnelProfile   `json:"profiles"`
	Source          tunnelSource      `json:"source"`
	Lists           []destinationList `json:"lists"`
	AllTargets      bool              `json:"allTargets,omitempty"`
	DestinationMode string            `json:"destinationMode,omitempty"`
	URLConfigured   bool              `json:"urlConfigured,omitempty"`
	destinationURL  string
	urlDestinations string
}

type storedTunnelPlan struct {
	Version         int    `json:"version"`
	DestinationURL  string `json:"destinationURL,omitempty"`
	URLDestinations string `json:"urlDestinations,omitempty"`
	tunnelPlan
}

func (s store) loadKillSwitch() (bool, error) {
	if err := checkPrivateDir(s.root); err != nil {
		return false, err
	}
	var enabled *bool
	err := readJSON(filepath.Join(s.root, "tunnel-kill-switch.json"), &enabled)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil || enabled == nil {
		return false, errStore
	}
	return *enabled, nil
}

func (s store) saveKillSwitch(enabled bool) error {
	if err := checkPrivateDir(s.root); err != nil {
		return err
	}
	return writeJSON(filepath.Join(s.root, "tunnel-kill-switch.json"), enabled)
}

func (s store) loadTunnelPlan() (tunnelPlan, error) {
	if err := checkPrivateDir(s.root); err != nil {
		return tunnelPlan{}, err
	}
	var persisted storedTunnelPlan
	err := readJSON(filepath.Join(s.root, "tunnel-plan.json"), &persisted)
	if errors.Is(err, fs.ErrNotExist) {
		return tunnelPlan{Source: tunnelSource{Mode: "all"}}, nil
	}
	if err != nil || persisted.Version != 1 || persisted.Revision == 0 || (!persisted.AllTargets && len(persisted.Lists) == 0) {
		return tunnelPlan{}, errStore
	}
	if err := validateTunnelPlan(&persisted.tunnelPlan); err != nil {
		return tunnelPlan{}, errStore
	}
	plan := persisted.tunnelPlan
	if persisted.DestinationURL != "" {
		if _, err := sourceURL(persisted.DestinationURL); err != nil || !normalizeDestinations(&persisted.URLDestinations) {
			return tunnelPlan{}, errStore
		}
		plan.destinationURL, plan.urlDestinations = persisted.DestinationURL, persisted.URLDestinations
	}
	plan.URLConfigured = plan.destinationURL != ""
	if !plan.AllTargets && plan.DestinationMode == "url" && !plan.URLConfigured {
		return tunnelPlan{}, errStore
	}
	return plan, nil
}

func (s store) saveTunnelPlan(ctx context.Context, plan tunnelPlan, address, snapshot string) (tunnelPlan, error) {
	if err := validateTunnelPlan(&plan); err != nil {
		return tunnelPlan{}, err
	}
	if err := checkPrivateDir(s.root); err != nil {
		return tunnelPlan{}, err
	}
	lock := flock.New(filepath.Join(s.root, ".tunnel-plan.json.lock"), flock.SetPermissions(0600))
	acquired, err := lock.TryLock()
	if err != nil {
		return tunnelPlan{}, errStore
	}
	if !acquired {
		return tunnelPlan{}, errTunnelConflict
	}
	defer lock.Unlock()

	current, err := s.loadTunnelPlan()
	if err != nil {
		return tunnelPlan{}, err
	}
	if plan.Revision != current.Revision || plan.Revision == ^uint32(0) {
		return tunnelPlan{}, errTunnelConflict
	}
	if err := s.checkTunnelProfiles(plan.Profiles); err != nil {
		return tunnelPlan{}, err
	}
	plan.destinationURL, plan.urlDestinations = current.destinationURL, current.urlDestinations
	if address != "" || snapshot != "" {
		if plan.AllTargets || plan.DestinationMode != "url" {
			return tunnelPlan{}, errTunnelSettings
		}
		if current.URLConfigured && snapshot == "" {
			return tunnelPlan{}, errDestinationReview
		}
		if address == "" {
			address = current.destinationURL
		}
		text, err := s.fetchDestinationURL(ctx, address)
		if err != nil {
			return tunnelPlan{}, err
		}
		if snapshot != "" && snapshot != destinationSnapshot(current.Revision, address, text) {
			return tunnelPlan{}, errDestinationReview
		}
		plan.destinationURL, plan.urlDestinations = address, text
	}
	plan.URLConfigured = plan.destinationURL != ""
	if !plan.AllTargets && plan.DestinationMode != "" {
		selected, err := s.effectiveDestinationLists(ctx, plan)
		if err != nil {
			return tunnelPlan{}, err
		}
		if len(plan.Lists) == 0 {
			plan.Lists = selected
		}
	}
	plan.Revision++
	err = s.writeTunnelPlan(plan)
	return plan, err
}

func (s store) writeTunnelPlan(plan tunnelPlan) error {
	return writeJSON(filepath.Join(s.root, "tunnel-plan.json"), storedTunnelPlan{Version: 1,
		DestinationURL: plan.destinationURL, URLDestinations: plan.urlDestinations, tunnelPlan: plan})
}

func (s store) checkTunnelProfiles(profiles []tunnelProfile) error {
	for _, entry := range s.resolveTunnelProfiles(profiles) {
		if entry.err != nil {
			return entry.err
		}
	}
	return nil
}

type tunnelCandidate struct {
	profile profile
	err     error
}

// Each selected subscription is read under its lock once per operation.
func (s store) resolveTunnelProfiles(selected []tunnelProfile) []tunnelCandidate {
	type snapshotIndex struct {
		profiles map[string]profile
		err      error
	}
	subscriptions := make(map[string]snapshotIndex)
	candidates := make([]tunnelCandidate, 0, len(selected))
	for _, ref := range selected {
		index, ok := subscriptions[ref.Subscription]
		if !ok {
			sub, lock, err := s.open(ref.Subscription, false)
			if errors.Is(err, errMissing) {
				err = errTunnelProfile
			}
			index = snapshotIndex{err: err}
			if err == nil {
				index.profiles = make(map[string]profile)
				if sub.profiles.Current != nil {
					for _, node := range sub.profiles.Current.Profiles {
						index.profiles[node.ID] = node
					}
				}
				_ = lock.Unlock()
			}
			subscriptions[ref.Subscription] = index
		}
		entry := tunnelCandidate{err: index.err}
		if entry.err == nil {
			if node, exists := index.profiles[ref.ID]; exists {
				entry.profile = node
			} else {
				entry.err = errTunnelProfile
			}
		}
		candidates = append(candidates, entry)
	}
	return candidates
}

func validateTunnelPlan(plan *tunnelPlan) error {
	if !slices.Contains([]string{"", "url", "primary"}, plan.DestinationMode) ||
		len(plan.Profiles) < 1 || len(plan.Profiles) > 32 || len(plan.Lists) > 16 {
		return errTunnelSettings
	}
	seen := make(map[tunnelProfile]bool)
	for _, profile := range plan.Profiles {
		if !validID.MatchString(profile.Subscription) || !validHash.MatchString(profile.ID) || seen[profile] {
			return errTunnelSettings
		}
		seen[profile] = true
	}
	if !normalizeTunnelSource(&plan.Source) {
		return errTunnelSettings
	}
	var enabled bool
	names := make(map[string]bool)
	for i := range plan.Lists {
		list := &plan.Lists[i]
		list.Name = strings.TrimSpace(list.Name)
		key := strings.ToLower(list.Name)
		if key == "" || !utf8.ValidString(list.Name) || utf8.RuneCountInString(list.Name) > 64 ||
			strings.ContainsFunc(list.Name, unicode.IsControl) || names[key] ||
			!normalizeDestinations(&list.Destinations) {
			return errTunnelSettings
		}
		names[key] = true
		enabled = enabled || list.Enabled
	}
	if !enabled && ((!plan.AllTargets && plan.DestinationMode == "") || len(plan.Lists) > 0) {
		return errTunnelSettings
	}
	return nil
}

func normalizeTunnelSource(source *tunnelSource) bool {
	if source.Mode == "all" {
		return len(source.Devices) == 0
	}
	if !slices.Contains([]string{"include", "exclude"}, source.Mode) || len(source.Devices) == 0 || len(source.Devices) > 128 {
		return false
	}
	seen := make(map[string]bool)
	for i, raw := range source.Devices {
		addr, err := net.ParseMAC(raw)
		if err != nil || len(addr) != 6 || addr[0]&1 != 0 || addr.String() == "00:00:00:00:00:00" || seen[addr.String()] {
			return false
		}
		source.Devices[i] = addr.String()
		seen[addr.String()] = true
	}
	return true
}

func normalizeDestinations(text *string) bool {
	if len(*text) > 8*1024 {
		return false
	}
	seen := make(map[string]bool)
	var lines []string
	for line := range strings.SplitSeq(strings.TrimPrefix(*text, "\ufeff"), "\n") {
		address, _, _ := strings.Cut(line, "#")
		address = strings.TrimSpace(address)
		if address == "" {
			continue
		}
		address, ok := tunnelDestination(address)
		if !ok {
			return false
		}
		if !seen[address] {
			lines = append(lines, address)
			seen[address] = true
		}
	}
	*text = strings.Join(lines, "\n")
	return len(lines) > 0
}

func tunnelDestination(address string) (string, bool) {
	if addr, err := netip.ParseAddr(address); err == nil {
		return addr.String(), addr.Zone() == "" && !addr.Is4In6()
	}
	if prefix, err := netip.ParsePrefix(address); err == nil {
		return prefix.Masked().String(), prefix.Bits() != 0 && !prefix.Addr().Is4In6()
	}
	domain := strings.ToLower(strings.TrimSuffix(address, "."))
	host := strings.TrimPrefix(domain, "*.")
	if len(host) > 253 || !strings.Contains(host, ".") || strings.Trim(host, "0123456789.") == "" {
		return "", false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, character := range label {
			if (character < 'a' || character > 'z') && (character < '0' || character > '9') &&
				character != '-' && character != '_' {
				return "", false
			}
		}
	}
	return domain, true
}
