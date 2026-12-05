package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"time"

	"github.com/gofrs/flock"
)

const stateVersion = 1

type configMode int

const (
	upsertConfig configMode = iota
	addConfig
	editConfig
)

var (
	errSettings = errors.New("invalid-settings")
	errStore    = errors.New("storage-error")
	errMissing  = errors.New("subscription-not-found")
	errExists   = errors.New("subscription-exists")
	errBusy     = errors.New("update-in-progress")
	errRollback = errors.New("no-previous-snapshot")
	validID     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	validHash   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type settings struct {
	Version       int      `json:"version"`
	Source        string   `json:"source"`
	Enabled       bool     `json:"enabled"`
	IntervalHours int      `json:"intervalHours"`
	Countries     []string `json:"countries,omitempty"`
	Priorities    []string `json:"priorities"`
	NameFilter    string   `json:"nameFilter,omitempty"`
	Exclude       []string `json:"exclude,omitempty"`
}

type snapshot struct {
	Digest   string    `json:"digest"`
	SavedAt  time.Time `json:"savedAt"`
	Profiles []profile `json:"profiles"`
}

type snapshots struct {
	Version  int       `json:"version"`
	Current  *snapshot `json:"current"`
	Previous *snapshot `json:"previous,omitempty"`
}

type refreshStatus struct {
	LastAttempt time.Time `json:"lastAttempt"`
	LastSuccess time.Time `json:"lastSuccess"`
	NextAttempt time.Time `json:"nextAttempt"`
	Failures    int       `json:"failures"`
	Received    int       `json:"received"`
	Rejected    int       `json:"rejected"`
	Error       string    `json:"error,omitempty"`
}

type summary struct {
	ID              string                      `json:"id,omitempty"`
	State           string                      `json:"state"`
	Enabled         bool                        `json:"enabled"`
	IntervalHours   int                         `json:"intervalHours"`
	Active          int                         `json:"activeProfiles"`
	Previous        int                         `json:"previousProfiles"`
	Received        int                         `json:"received"`
	Rejected        int                         `json:"rejected"`
	Failures        int                         `json:"failures"`
	HTTPSStatus     int                         `json:"httpsStatus,omitempty"`
	HTTPSResponseMs int64                       `json:"httpsResponseMs,omitempty"`
	TVNetwork       map[string]tvEndpointResult `json:"tvNetwork,omitempty"`
	LastSuccess     time.Time                   `json:"lastSuccess,omitzero"`
	NextAttempt     time.Time                   `json:"nextAttempt,omitzero"`
	Error           string                      `json:"error,omitempty"`
	Subscriptions   []summary                   `json:"subscriptions,omitempty"`
	Tunnel          *tunnelReadiness            `json:"tunnel,omitempty"`
	Policy          *tunnelPolicy               `json:"policy,omitempty"`
}

type store struct {
	root        string
	requireRoot bool
	get         func(context.Context, string) ([]byte, error)
	primaryList func(context.Context) (string, error)
	now         func() time.Time
	tunnel      *tunnelRuntime
}

type subscription struct {
	id       string
	dir      string
	config   settings
	profiles snapshots
	status   refreshStatus
}

func validateSettings(config settings) error {
	if config.Version != stateVersion {
		return errSettings
	}
	if _, err := sourceURL(config.Source); err != nil {
		return err
	}
	return validateFilters(config)
}

func validateFilters(config settings) error {
	if !slices.Contains([]int{1, 3, 6, 12, 24}, config.IntervalHours) ||
		len(config.NameFilter) > 256 || len(config.Exclude) > 1024 {
		return errSettings
	}
	if _, err := regexp.Compile(config.NameFilter); err != nil {
		return errSettings
	}
	for _, countries := range [][]string{config.Countries, config.Priorities} {
		if len(countries) > 64 {
			return errSettings
		}
		for _, country := range countries {
			if len(country) != 2 || country[0] < 'A' || country[0] > 'Z' || country[1] < 'A' || country[1] > 'Z' {
				return errSettings
			}
		}
	}
	for _, id := range config.Exclude {
		if !validHash.MatchString(id) {
			return errSettings
		}
	}
	return nil
}

func (s store) open(id string, create bool) (*subscription, *flock.Flock, error) {
	if !validID.MatchString(id) {
		return nil, nil, errSettings
	}
	if create && !s.requireRoot {
		if err := os.MkdirAll(s.root, 0700); err != nil {
			return nil, nil, errStore
		}
	}
	if err := checkPrivateDir(s.root); err != nil {
		return nil, nil, err
	}
	lock := flock.New(filepath.Join(s.root, "."+id+".lock"), flock.SetPermissions(0600))
	if acquired, err := lock.TryLock(); err != nil {
		return nil, nil, errStore
	} else if !acquired {
		return nil, nil, errBusy
	}
	dir := filepath.Join(s.root, id)
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			_ = lock.Unlock()
			return nil, nil, errStore
		}
	}
	if err := checkPrivateDir(dir); err != nil {
		_ = lock.Unlock()
		return nil, nil, err
	}
	sub := &subscription{id: id, dir: dir}
	for _, entry := range []struct {
		name   string
		target any
	}{{"settings.json", &sub.config}, {"snapshots.json", &sub.profiles}, {"status.json", &sub.status}} {
		if err := readJSON(filepath.Join(dir, entry.name), entry.target); err != nil &&
			!(errors.Is(err, fs.ErrNotExist) && (create || entry.name != "settings.json")) {
			_ = lock.Unlock()
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil, errMissing
			}
			return nil, nil, errStore
		}
	}
	if sub.profiles.Version != 0 && sub.profiles.Version != stateVersion {
		_ = lock.Unlock()
		return nil, nil, errStore
	}
	return sub, lock, nil
}

func checkPrivateDir(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return errMissing
	}
	if err != nil || !info.IsDir() || !ownedByService(info) || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return errStore
	}
	return nil
}

func readJSON(path string, value any) error {
	const maxStateSize = 16 * 1024 * 1024
	original, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !original.Mode().IsRegular() {
		return errStore
	}
	file, err := openStateFile(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(original, info) || !info.Mode().IsRegular() || !ownedByService(info) ||
		runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 || info.Size() > maxStateSize {
		return errStore
	}
	data, err := readBounded(file, maxStateSize)
	if err != nil {
		return errStore
	}
	defer clear(data)
	return json.Unmarshal(data, value)
}

func writeJSON(path string, value any) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return errStore
	}
	defer os.Remove(f.Name())
	encodeErr := json.NewEncoder(f).Encode(value)
	syncErr := f.Sync()
	closeErr := f.Close()
	if encodeErr != nil || syncErr != nil || closeErr != nil || os.Rename(f.Name(), path) != nil {
		return errStore
	}
	if runtime.GOOS != "windows" {
		d, err := os.Open(dir)
		if err != nil {
			return errStore
		}
		defer d.Close()
		if err := d.Sync(); err != nil {
			return errStore
		}
	}
	return nil
}

func (s store) configure(id string, config settings) (summary, error) {
	return s.saveConfig(id, config, upsertConfig)
}

func (s store) saveConfig(id string, config settings, mode configMode) (summary, error) {
	if err := validateFilters(config); err != nil {
		return summary{}, err
	}
	if config.Source != "" {
		if _, err := sourceURL(config.Source); err != nil {
			return summary{}, err
		}
	}
	sub, lock, err := s.open(id, mode != editConfig && config.Source != "")
	if err != nil {
		return summary{}, err
	}
	defer lock.Unlock()
	if sub.config.Version == stateVersion {
		if mode == addConfig {
			return summary{}, errExists
		}
		config.Enabled = sub.config.Enabled
		if config.Source == "" {
			config.Source = sub.config.Source
		}
	}
	if err := validateSettings(config); err != nil {
		return summary{}, err
	}
	if err := writeJSON(filepath.Join(sub.dir, "settings.json"), config); err != nil {
		return summary{}, err
	}
	// An edited source or filter becomes due immediately and the old snapshot stays usable.
	sub.config = config
	sub.status.NextAttempt = time.Time{}
	sub.status.Error = ""
	sub.status.Failures = 0
	if err := sub.saveStatus(); err != nil {
		return summary{}, err
	}
	return sub.summary("configured"), nil
}

func (s store) subscriptionIDs() ([]string, error) {
	if err := checkPrivateDir(s.root); err != nil {
		if errors.Is(err, errMissing) {
			return nil, nil
		}
		return nil, err
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, errStore
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() && validID.MatchString(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids, nil
}

func (s store) refreshDue(ctx context.Context) (summary, error) {
	output := summary{State: "scheduled"}
	ids, err := s.subscriptionIDs()
	if err != nil {
		return output, err
	}
	var firstFailure error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return output, err
		}
		item, err := s.refresh(ctx, id, false)
		if err != nil {
			item.ID, item.State, item.Error = id, "error", publicError(err)
			if errors.Is(err, errBusy) {
				item.State = "busy"
			} else if firstFailure == nil {
				firstFailure = err
			}
		}
		output.Subscriptions = append(output.Subscriptions, item)
	}
	return output, firstFailure
}

func (s store) refresh(ctx context.Context, id string, now bool) (summary, error) {
	sub, lock, err := s.open(id, false)
	if err != nil {
		return summary{}, err
	}
	defer lock.Unlock()
	if err := validateSettings(sub.config); err != nil {
		return sub.summary("error"), err
	}
	if !sub.config.Enabled {
		return sub.summary("disabled"), nil
	}
	t := s.now().UTC()
	if t.Before(sub.status.LastAttempt.Add(time.Minute)) || !now && t.Before(sub.status.NextAttempt) {
		return sub.summary("deferred"), nil
	}
	sub.status.LastAttempt = t
	data, err := s.get(ctx, sub.config.Source)
	var imported importResult
	if err == nil {
		defer clear(data)
		imported, err = importFeed(ctx, data, sub.config)
		sub.status.Received, sub.status.Rejected = imported.received, imported.rejected
	}
	if ctx.Err() != nil {
		return sub.summary("deferred"), ctx.Err()
	}
	if err != nil {
		sub.status.Failures = min(sub.status.Failures+1, 7)
		sub.status.Error = publicError(err)
		delay := time.Minute * (1 << (sub.status.Failures - 1))
		sub.status.NextAttempt = t.Add(min(delay, time.Hour))
		if err := sub.saveStatus(); err != nil {
			return sub.summary("error"), err
		}
		return sub.summary("error"), err
	}

	serialized, err := json.Marshal(imported.profiles)
	if err != nil {
		return sub.summary("error"), errStore
	}
	nextDigest := digest(serialized)
	clear(serialized)
	state := "unchanged"
	if sub.profiles.Current == nil || sub.profiles.Current.Digest != nextDigest {
		sub.profiles = snapshots{Version: stateVersion, Previous: sub.profiles.Current,
			Current: &snapshot{Digest: nextDigest, SavedAt: t, Profiles: imported.profiles}}
		if err := writeJSON(filepath.Join(sub.dir, "snapshots.json"), sub.profiles); err != nil {
			return sub.summary("error"), err
		}
		state = "updated"
	}
	sub.status.LastSuccess = t
	sub.status.NextAttempt = t.Add(time.Duration(sub.config.IntervalHours) * time.Hour)
	sub.status.Error, sub.status.Failures = "", 0
	if err := sub.saveStatus(); err != nil {
		return sub.summary("error"), err
	}
	return sub.summary(state), nil
}

func (s store) rollback(id string) (summary, error) {
	sub, lock, err := s.open(id, false)
	if err != nil {
		return summary{}, err
	}
	defer lock.Unlock()
	if sub.profiles.Previous == nil {
		return sub.summary("error"), errRollback
	}
	sub.profiles.Current, sub.profiles.Previous = sub.profiles.Previous, sub.profiles.Current
	if err := writeJSON(filepath.Join(sub.dir, "snapshots.json"), sub.profiles); err != nil {
		return sub.summary("error"), err
	}
	return sub.summary("rolled-back"), nil
}

func (s store) setEnabled(id string, enabled bool) (summary, error) {
	sub, lock, err := s.open(id, false)
	if err != nil {
		return summary{}, err
	}
	defer lock.Unlock()
	if err := validateSettings(sub.config); err != nil {
		return sub.summary("error"), err
	}
	sub.config.Enabled = enabled
	if err := writeJSON(filepath.Join(sub.dir, "settings.json"), sub.config); err != nil {
		return sub.summary("error"), err
	}
	state := "disabled"
	if enabled {
		state = "enabled"
		sub.status.NextAttempt = time.Time{}
		if err := sub.saveStatus(); err != nil {
			return sub.summary("error"), err
		}
	}
	return sub.summary(state), nil
}

func (s store) status(id string) (summary, error) {
	sub, lock, err := s.open(id, false)
	if err != nil {
		return summary{}, err
	}
	defer lock.Unlock()
	return sub.summary("status"), nil
}

func (s store) remove(id string) (summary, error) {
	sub, lock, err := s.open(id, false)
	if err != nil {
		return summary{}, err
	}
	defer lock.Unlock()
	temporary, err := os.MkdirTemp(s.root, ".removed-")
	if err != nil {
		return summary{}, errStore
	}
	defer os.Remove(temporary)
	retired := filepath.Join(temporary, "subscription")
	if err := os.Rename(sub.dir, retired); err != nil {
		return summary{}, errStore
	}
	if err := os.RemoveAll(retired); err != nil {
		return summary{}, errStore
	}
	return summary{ID: id, State: "removed"}, nil
}

func (sub *subscription) saveStatus() error {
	return writeJSON(filepath.Join(sub.dir, "status.json"), sub.status)
}

func (sub *subscription) summary(state string) summary {
	status := summary{ID: sub.id, State: state, Enabled: sub.config.Enabled, IntervalHours: sub.config.IntervalHours,
		Received: sub.status.Received, Rejected: sub.status.Rejected, Failures: sub.status.Failures,
		LastSuccess: sub.status.LastSuccess, NextAttempt: sub.status.NextAttempt, Error: sub.status.Error}
	if sub.profiles.Current != nil {
		status.Active = len(sub.profiles.Current.Profiles)
	}
	if sub.profiles.Previous != nil {
		status.Previous = len(sub.profiles.Previous.Profiles)
	}
	return status
}

func publicError(err error) string {
	for _, expected := range []error{
		errSource, errSettings, errFeed, errEmpty, errLarge, errTLS, errHTTP, errStore, errMissing, errExists,
		errBusy, errRollback, errProfileMissing, errXrayConfig, errXrayUnavailable, errSocksUnavailable,
		errProbeTimeout, errProbeHTTPS, errProbeHTTPResponse, errTunnelSettings, errTunnelConflict, errTunnelProfile,
		errTunnelNotConfigured, errTunnelCheckBusy, errNoValidTunnel, errNoReachableTunnel, errTunnelRuntimeUnavailable,
		errTunnelStartFailed, errTunnelInterrupted, errTunnelCleanupFailed, errStockVPNActive, errStockVPNUnknown,
		errTunnelNetworkUnsupported, errTunnelWatchdogFailed, errTunnelDNSRelayFailed, errTunnelClassifierFailed,
		errTunnelPolicyPrepareFailed, errTunnelPolicyApplyFailed,
		errTunnelIPv6Protection, errTunnelProtectionFailed, errTunnelProtectionHeld,
		errPrimaryDestinations, errDestinationList, errDestinationReview,
		errXrayEndpointDenied, errXrayEndpointUnavailable,
	} {
		if errors.Is(err, expected) {
			return expected.Error()
		}
	}
	return "operation-failed"
}
