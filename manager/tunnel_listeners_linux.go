package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type localListener struct {
	protocol string
	address  [4]byte
	port     int
}

func ownsListeners(pid int, listeners ...localListener) bool {
	proc := fmt.Sprintf("/proc/%d", pid)
	files, err := os.ReadDir(filepath.Join(proc, "fd"))
	if err != nil {
		return false
	}
	sockets := make(map[string]bool)
	for _, file := range files {
		target, err := os.Readlink(filepath.Join(proc, "fd", file.Name()))
		if inode, ok := strings.CutPrefix(target, "socket:["); err == nil && ok {
			sockets[strings.TrimSuffix(inode, "]")] = true
		}
	}
	for _, listener := range listeners {
		if !listenerOwned(filepath.Join(proc, "net", listener.protocol), listener, sockets) {
			return false
		}
	}
	return true
}

func listenerOwned(path string, listener localListener, sockets map[string]bool) bool {
	table, err := os.Open(path)
	if err != nil {
		return false
	}
	defer table.Close()
	a := listener.address
	port := fmt.Sprintf(":%04X", listener.port)
	exact := strings.ToUpper(hex.EncodeToString([]byte{a[3], a[2], a[1], a[0]})) + port
	scanner := bufio.NewScanner(table)
	found := false
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 || listener.protocol == "tcp" && fields[3] != "0A" {
			continue
		}
		if fields[1] == "00000000"+port {
			return false
		}
		if fields[1] == exact {
			if !sockets[fields[9]] {
				return false
			}
			found = true
		}
	}
	return found && scanner.Err() == nil
}

func waitOwnedListeners(ctx context.Context, pid int, listeners ...localListener) bool {
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ownsListeners(pid, listeners...) {
			return true
		}
		select {
		case <-check.Done():
			return false
		case <-ticker.C:
		}
	}
}

func ownsProbeListener(pid, port int) bool {
	return ownsListeners(pid, localListener{"tcp", [4]byte{127, 0, 0, 1}, port})
}
