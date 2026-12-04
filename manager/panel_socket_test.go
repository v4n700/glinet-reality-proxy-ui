package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPanelSocketReopensAfterUncleanStop(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Flint 2 socket lifecycle uses Linux Unix-domain sockets")
	}
	dir, err := os.MkdirTemp("", "reality-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(dir); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(dir, "panel.sock")
	first, err := listenPanel(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("socket permissions = %v, %v", info, err)
	}
	if duplicate, err := listenPanel(path); !errors.Is(err, os.ErrExist) {
		if duplicate != nil {
			_ = duplicate.Close()
		}
		t.Fatalf("opening a second live listener = %v, want os.ErrExist", err)
	}
	first.SetUnlinkOnClose(false)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)

	listener, err := listenPanel(path)
	if err != nil {
		t.Fatal(err)
	}
	s := store{root: privateStoreDir(t), requireRoot: true, now: time.Now}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.servePanel(context.Background(), listener)
	}()
	defer func() {
		_ = listener.Close()
		<-done
	}()
	client, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(client, "{\"action\":\"list\"}\n"); err != nil {
		t.Fatal(err)
	}
	var reply panelReply
	if err := json.NewDecoder(client).Decode(&reply); err != nil || reply.Error != "" {
		t.Fatalf("empty list after restart = %+v, %v", reply, err)
	}
}

func TestPanelReadsOneRequestWithoutWaitingForConnectionClose(t *testing.T) {
	s := store{root: privateStoreDir(t), requireRoot: true, now: time.Now}
	for _, trial := range []struct {
		name  string
		input string
		error string
	}{
		{name: "empty list", input: "{\"action\":\"list\"}\n"},
		{name: "oversized request", input: strings.Repeat(" ", panelRequestSize+1), error: "invalid-settings"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer client.Close()
			go func() {
				defer server.Close()
				s.handlePanelConn(context.Background(), server)
			}()
			if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(client, trial.input); err != nil {
				t.Fatal(err)
			}
			var reply panelReply
			if err := json.NewDecoder(client).Decode(&reply); err != nil {
				t.Fatal(err)
			}
			if reply.Error != trial.error {
				t.Fatalf("error = %q, want %q", reply.Error, trial.error)
			}
		})
	}
}
