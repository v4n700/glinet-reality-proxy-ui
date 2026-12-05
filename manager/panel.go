package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type panelRequest struct {
	Action              string      `json:"action"`
	ID                  string      `json:"id"`
	Source              string      `json:"source"`
	New                 bool        `json:"new"`
	Enabled             *bool       `json:"enabled"`
	Interval            int         `json:"intervalHours"`
	Countries           []string    `json:"countries"`
	Priority            []string    `json:"priority"`
	Name                string      `json:"nameFilter"`
	Exclude             []string    `json:"exclude"`
	Offset              int         `json:"offset"`
	Plan                *tunnelPlan `json:"plan"`
	Revision            uint32      `json:"revision"`
	DestinationSnapshot string      `json:"destinationSnapshot"`
}

type panelEntry struct {
	summary
	Countries  []string `json:"countries"`
	Priority   []string `json:"priority"`
	NameFilter string   `json:"nameFilter"`
	Exclude    []string `json:"exclude"`
}

type panelReply struct {
	Entries           []panelEntry       `json:"entries,omitempty"`
	Update            *summary           `json:"update,omitempty"`
	Profiles          *panelProfiles     `json:"profiles,omitempty"`
	Plan              *tunnelPlan        `json:"plan,omitempty"`
	Run               *tunnelRunState    `json:"run,omitempty"`
	KillSwitch        *bool              `json:"killSwitch,omitempty"`
	Destinations      int                `json:"destinations,omitempty"`
	DestinationReview *destinationReview `json:"destinationReview,omitempty"`
	Error             string             `json:"error,omitempty"`
}

const (
	profilePageSize  = 25
	panelRequestSize = 16 * 1024
)

type panelNode struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Country string `json:"country"`
	Host    string `json:"host,omitempty"`
	Port    uint16 `json:"port,omitempty"`
}

type panelProfiles struct {
	Nodes  []panelNode `json:"nodes"`
	Offset int         `json:"offset"`
	Total  int         `json:"total"`
	Limit  int         `json:"limit"`
}

func runPanel(ctx context.Context, s store, input io.Reader) panelReply {
	data, err := readBounded(input, panelRequestSize)
	if err != nil {
		return panelReply{Error: publicError(err)}
	}
	defer clear(data)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var request panelRequest
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF {
		return panelReply{Error: publicError(errSettings)}
	}
	switch request.Action {
	case "tunnel_plan":
		plan, err := s.loadTunnelPlan()
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{Plan: &plan, Run: s.tunnel.status()}
	case "tunnel_status":
		return panelReply{Run: s.tunnel.status()}
	case "tunnel_options":
		enabled, err := s.loadKillSwitch()
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{KillSwitch: &enabled}
	case "set_kill_switch":
		if request.Enabled == nil {
			return panelReply{Error: publicError(errTunnelSettings)}
		}
		if err := s.saveKillSwitch(*request.Enabled); err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{KillSwitch: request.Enabled}
	case "start_tunnel":
		if err := s.tunnel.start(s, request.Revision); err != nil {
			return panelReply{Run: s.tunnel.status(), Error: publicError(err)}
		}
		return panelReply{Run: s.tunnel.status()}
	case "stop_tunnel":
		if s.tunnel == nil {
			return panelReply{Error: publicError(errTunnelRuntimeUnavailable)}
		}
		if err := s.tunnel.stop(); err != nil {
			return panelReply{Run: s.tunnel.status(), Error: publicError(err)}
		}
		return panelReply{Run: s.tunnel.status()}
	case "save_tunnel_plan":
		if request.Plan == nil {
			return panelReply{Error: publicError(errTunnelSettings)}
		}
		plan, err := s.saveTunnelPlan(ctx, *request.Plan, strings.TrimSpace(request.Source), request.DestinationSnapshot)
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{Plan: &plan}
	case "check_destination_url":
		plan, err := s.loadTunnelPlan()
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		address := strings.TrimSpace(request.Source)
		if address == "" {
			address = plan.destinationURL
		}
		text, err := s.fetchDestinationURL(ctx, address)
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{
			Destinations: strings.Count(text, "\n") + 1,
			DestinationReview: &destinationReview{
				Snapshot: destinationSnapshot(plan.Revision, address, text),
				Added:    destinationDifference(plan.urlDestinations, text),
				Removed:  destinationDifference(text, plan.urlDestinations),
			},
		}
	case "check_tunnel":
		result, err := s.checkSavedTunnel(ctx, packagedXray)
		if err != nil {
			if result.Tunnel == nil {
				return panelReply{Error: publicError(err)}
			}
			result.State = "error"
			result.Error = publicError(err)
		}
		return panelReply{Update: &result}
	}
	if request.Action == "list" {
		entries, err := s.panelEntries()
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{Entries: entries}
	}
	if !validID.MatchString(request.ID) {
		return panelReply{Error: publicError(errSettings)}
	}
	if request.Action == "profiles" {
		result, err := s.panelProfiles(request.ID, request.Offset)
		if err != nil {
			return panelReply{Error: publicError(err)}
		}
		return panelReply{Profiles: &result}
	}
	result, err := applyPanelAction(ctx, s, request)
	reply := panelReply{Update: &result}
	if err != nil {
		reply.Error = publicError(err)
	}
	return reply
}

func applyPanelAction(ctx context.Context, s store, request panelRequest) (summary, error) {
	switch request.Action {
	case "configure":
		mode := editConfig
		if request.New && strings.TrimSpace(request.Source) == "" {
			return summary{}, errSource
		}
		if request.New {
			mode = addConfig
		}
		config := settings{Version: stateVersion, Source: strings.TrimSpace(request.Source), Enabled: true,
			IntervalHours: request.Interval, Countries: request.Countries, Priorities: request.Priority,
			NameFilter: request.Name, Exclude: request.Exclude}
		return s.saveConfig(request.ID, config, mode)
	case "refresh":
		return s.refresh(ctx, request.ID, true)
	case "set_enabled":
		if request.Enabled != nil {
			return s.setEnabled(request.ID, *request.Enabled)
		}
	case "rollback":
		return s.rollback(request.ID)
	case "remove":
		return s.remove(request.ID)
	}
	return summary{}, errSettings
}

func (s store) panelProfiles(id string, offset int) (panelProfiles, error) {
	if offset < 0 {
		return panelProfiles{}, errSettings
	}
	sub, lock, err := s.open(id, false)
	if err != nil {
		return panelProfiles{}, err
	}
	defer lock.Unlock()
	result := panelProfiles{Nodes: []panelNode{}, Limit: profilePageSize}
	if sub.profiles.Current == nil {
		return result, nil
	}
	profiles := sub.profiles.Current.Profiles
	result.Total = len(profiles)
	result.Offset = min(offset, max(0, result.Total-1)/profilePageSize*profilePageSize)
	for _, node := range profiles[result.Offset:min(result.Total, result.Offset+profilePageSize)] {
		result.Nodes = append(result.Nodes, panelNode{
			ID: node.ID, Name: node.Name, Country: node.Country, Host: node.Host, Port: node.Port,
		})
	}
	return result, nil
}

func (s store) panelEntries() ([]panelEntry, error) {
	ids, err := s.subscriptionIDs()
	if err != nil {
		return nil, err
	}
	var entries []panelEntry
	for _, id := range ids {
		sub, lock, err := s.open(id, false)
		if errors.Is(err, errMissing) {
			continue
		}
		if err != nil {
			entries = append(entries, panelEntry{summary: summary{ID: id, State: "unavailable", Error: publicError(err)}})
			continue
		}
		entries = append(entries, panelEntry{
			summary: sub.summary("status"), Countries: sub.config.Countries, Priority: sub.config.Priorities,
			NameFilter: sub.config.NameFilter, Exclude: sub.config.Exclude,
		})
		_ = lock.Unlock()
	}
	return entries, nil
}
