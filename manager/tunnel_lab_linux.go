//go:build realitylab

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var labWorkspace = regexp.MustCompile(`^/tmp/glinet-reality-policy\.[a-zA-Z0-9]{6}$`)
var labToken = regexp.MustCompile(`^[0-9a-f]{24}$`)

func runLabCommand(ctx context.Context, args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "lab-serve-tunnel":
		if len(args) != 4 || !labWorkspace.MatchString(args[1]) || !labToken.MatchString(args[2]) {
			return true, errSettings
		}
		ns, err := os.Readlink("/proc/self/ns/net")
		if err != nil || ns != args[3] || checkPrivateDir(args[1]) != nil {
			return true, errSettings
		}
		root := filepath.Join(args[1], "state")
		if err := checkPrivateDir(root); err != nil {
			return true, err
		}
		s := store{
			root: root, requireRoot: true, get: fetchFeed, now: time.Now,
			tunnel: newTunnelRuntime(ctx, labTunnelDriver(args[1], args[2], ns)),
		}
		return true, s.runService(ctx, filepath.Join(args[1], "panel.sock"))
	case "lab-tunnel-request":
		if len(args) != 3 || !labWorkspace.MatchString(args[1]) || len(args[2]) > 200 || strings.Contains(args[2], "\n") {
			return true, errSettings
		}
		return true, sendLabRequest(args[1], args[2])
	default:
		return false, nil
	}
}

func sendLabRequest(dir, request string) error {
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "panel.sock"), time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := fmt.Fprintln(conn, request); err != nil {
		return err
	}
	var reply panelReply
	if err := json.NewDecoder(io.LimitReader(conn, panelRequestSize)).Decode(&reply); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(reply)
}

func labTunnelDriver(dir, token, namespace string) tunnelDriver {
	return func(ctx context.Context, policy tunnelPolicy, node profile, report func(string)) (runErr error) {
		config, err := lanXrayConfig(ctx, node, [2]string{"127.0.0.1", "::1"}, [2]int{15444, 15445},
			15448, netip.MustParseAddrPort("198.51.100.2:53"))
		if err != nil {
			return err
		}
		defer clear(config)
		check, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = testXrayConfig(check, filepath.Join(dir, "xray"), config)
		cancel()
		if err != nil {
			return err
		}
		work, err := os.MkdirTemp(dir, "candidate-")
		if err != nil {
			return err
		}
		defer func() {
			// Keep the undo journal available if rollback could not finish.
			if !errors.Is(runErr, errTunnelCleanupFailed) {
				_ = os.RemoveAll(work)
			}
		}()
		if err := writePolicyInputs(work, policy, config); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "/bin/sh", filepath.Join(dir, "netns.sh"),
			dir, token, "panel-worker", work, namespace, strconv.Itoa(os.Getpid()))
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 8 * time.Second
		output, writer := io.Pipe()
		defer output.Close()
		defer writer.Close()
		cmd.Stdout = writer
		if err := cmd.Start(); err != nil {
			return err
		}
		outcome := make(chan error, 1)
		go func() {
			scanner := bufio.NewScanner(output)
			var failure error
			var needsCleanup bool
			for scanner.Scan() {
				switch scanner.Text() {
				case "connected", "blocked":
					report(scanner.Text())
				case "stock-vpn-active":
					failure = errStockVPNActive
				case "stock-vpn-unknown":
					failure = errStockVPNUnknown
				case "applying":
					needsCleanup = true
				case "released":
					needsCleanup = false
				}
			}
			_ = output.Close()
			if needsCleanup {
				failure = errTunnelCleanupFailed
			}
			outcome <- errors.Join(failure, scanner.Err())
		}()
		waitErr := cmd.Wait()
		_ = writer.Close()
		return errors.Join(waitErr, <-outcome)
	}
}
