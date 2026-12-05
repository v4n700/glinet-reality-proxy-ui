package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const usage = `Usage: reality-subscriptions <set|refresh|refresh-due|status|enable|disable|rollback|check|check-source|check-xray|probe-xray|check-tunnel|probe-tunnel|compile-tunnel-policy|schedule|oui> [flags]
  --root, --id        private state directory and subscription ID for state commands
  refresh-due        check all subscriptions in --root (no --id)
  set                 read the HTTPS source URL from standard input
  --interval          refresh interval in hours: 1, 3, 6, 12, 24 (default 6)
  --countries        restrict to comma-separated country codes (optional)
  --priority         preference order, comma-separated (default FI,SE)
  --name             include a profile when its name matches a Go regexp
  --exclude          omit comma-separated internal profile IDs
  refresh --now      request a refresh outside the scheduled interval
  check              read a feed from standard input without writing any files
  check-source       read a source URL from standard input and check the feed without writing any files
  check-xray         validate a saved --profile with the packaged Xray or an absolute --xray path
  probe-xray         test HTTPS through a saved --profile, or one VLESS URL from stdin with --from-stdin
  check-tunnel       validate the saved tunnel plan and its selected Xray configurations (no --id)
  probe-tunnel       try the saved profiles in order via temporary loopback SOCKS, stopping at an HTTPS success (no --id)
  compile-tunnel-policy  print effective source and destinations from the saved plan (no --id)
  --outbound-interface  bind the probe's Xray socket to an active interface (optional)
  --target           probe destination: status (default), youtube or tv-network
  schedule           run scheduled updates for an existing --root, optionally with --socket
  oui                read one panel request from standard input for an existing --root
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	if handled, err := runProtectionCommand(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, publicError(err))
			os.Exit(1)
		}
		return
	}
	if handled, err := runLabCommand(ctx, os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, publicError(err))
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "oui" || os.Args[1] == "schedule") {
		s, socket, err := serviceStore(os.Args[2:], os.Args[1] == "schedule")
		if os.Args[1] == "oui" {
			var reply panelReply
			if err == nil {
				reply = runPanel(ctx, s, os.Stdin)
			} else {
				reply.Error = publicError(err)
			}
			_ = json.NewEncoder(os.Stdout).Encode(reply)
			return
		}
		if err == nil {
			attachPackagedTunnel(ctx, &s, socket)
			err = s.runService(ctx, socket)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, publicError(err))
			os.Exit(1)
		}
		return
	}
	output, err := run(ctx, os.Args[1:], os.Stdin)
	if err != nil {
		if output.State == "" {
			output.State = "error"
		}
		output.Error = publicError(err)
	}
	_ = json.NewEncoder(os.Stdout).Encode(output)
	if err != nil {
		os.Exit(1)
	}
}

func serviceStore(args []string, scheduler bool) (store, string, error) {
	flags := flag.NewFlagSet("service", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "")
	var socket string
	if scheduler {
		flags.StringVar(&socket, "socket", "", "")
	}
	if flags.Parse(args) != nil || flags.NArg() != 0 || !filepath.IsAbs(*root) {
		return store{}, "", errSettings
	}
	if socket != "" && !filepath.IsAbs(socket) {
		return store{}, "", errSettings
	}
	return store{root: *root, requireRoot: true, get: fetchFeed, now: time.Now}, socket, nil
}

func (s store) schedule(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		_, _ = s.refreshDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func run(ctx context.Context, args []string, input io.Reader) (summary, error) {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "help") {
		fmt.Fprint(os.Stderr, usage)
		return summary{State: "help"}, nil
	}
	if len(args) == 0 {
		return summary{}, errSettings
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "")
	id := flags.String("id", "", "")
	force := flags.Bool("now", false, "")
	interval := flags.Int("interval", 6, "")
	countries := flags.String("countries", "", "")
	priorities := flags.String("priority", "FI,SE", "")
	name := flags.String("name", "", "")
	exclude := flags.String("exclude", "", "")
	profileID, xray := "", ""
	outboundInterface, probeTarget := "", "status"
	var fromStdin bool
	if command == "check-xray" || command == "probe-xray" {
		flags.StringVar(&profileID, "profile", "", "")
	}
	if command == "check-xray" || command == "probe-xray" || command == "check-tunnel" || command == "probe-tunnel" {
		flags.StringVar(&xray, "xray", packagedXray, "")
	}
	if command == "probe-xray" || command == "probe-tunnel" {
		flags.StringVar(&outboundInterface, "outbound-interface", "", "")
		flags.StringVar(&probeTarget, "target", "status", "")
	}
	if command == "probe-xray" {
		flags.BoolVar(&fromStdin, "from-stdin", false, "")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return summary{}, errSettings
	}
	switch command {
	case "check", "check-source", "check-xray", "probe-xray", "check-tunnel", "probe-tunnel", "compile-tunnel-policy",
		"set", "refresh", "refresh-due", "status", "enable", "disable", "rollback":
	default:
		return summary{}, errSettings
	}
	config := settings{Version: stateVersion, Enabled: true, IntervalHours: *interval,
		Countries: codes(*countries), Priorities: codes(*priorities), NameFilter: *name, Exclude: codes(*exclude)}
	if command == "check" || command == "check-source" {
		return checkFeed(ctx, command, input, config)
	}
	if fromStdin {
		if *root != "" || *id != "" || profileID != "" {
			return summary{}, errSettings
		}
		selected, err := readProbeProfile(ctx, input)
		if err != nil {
			return summary{}, err
		}
		return probeXray(ctx, xray, selected, outboundInterface, probeTarget)
	}
	if !filepath.IsAbs(*root) {
		return summary{}, errSettings
	}
	s := store{root: *root, get: fetchFeed, now: time.Now}
	if command == "refresh-due" && *id == "" && !*force {
		return s.refreshDue(ctx)
	}
	switch command {
	case "compile-tunnel-policy", "check-tunnel", "probe-tunnel":
		if *id != "" {
			return summary{}, errSettings
		}
		switch command {
		case "compile-tunnel-policy":
			return s.compileSavedTunnelPolicy(ctx)
		case "check-tunnel":
			return s.checkSavedTunnel(ctx, xray)
		default:
			return s.probeSavedTunnel(ctx, xray, outboundInterface, probeTarget)
		}
	}
	if !validID.MatchString(*id) {
		return summary{}, errSettings
	}
	switch command {
	case "check-xray":
		return s.checkXray(ctx, *id, profileID, xray)
	case "probe-xray":
		selected, err := s.savedProfile(*id, profileID)
		if err != nil {
			return summary{}, err
		}
		result, err := probeXray(ctx, xray, selected, outboundInterface, probeTarget)
		result.ID = *id
		return result, err
	case "set":
		source, err := readSource(input)
		if err != nil {
			return summary{}, err
		}
		config.Source = source
		return s.configure(*id, config)
	case "refresh":
		return s.refresh(ctx, *id, *force)
	case "status":
		return s.status(*id)
	case "enable", "disable":
		return s.setEnabled(*id, command == "enable")
	case "rollback":
		return s.rollback(*id)
	}
	return summary{}, errSettings
}

func checkFeed(ctx context.Context, command string, input io.Reader, config settings) (summary, error) {
	if err := validateFilters(config); err != nil {
		return summary{}, err
	}
	var data []byte
	var err error
	if command == "check-source" {
		source, sourceErr := readSource(input)
		if sourceErr != nil {
			return summary{}, sourceErr
		}
		data, err = fetchFeed(ctx, source)
	} else {
		data, err = readBounded(input, maxFeed)
	}
	if err != nil {
		return summary{}, err
	}
	defer clear(data)
	result, err := importFeed(ctx, data, config)
	return summary{State: "checked", Active: len(result.profiles), Received: result.received, Rejected: result.rejected}, err
}

func readSource(input io.Reader) (string, error) {
	data, err := readBounded(input, 4096)
	if err != nil {
		return "", err
	}
	defer clear(data)
	return strings.TrimSpace(string(data)), nil
}

func codes(list string) []string {
	var result []string
	for _, value := range strings.Split(list, ",") {
		if value = strings.TrimSpace(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}
