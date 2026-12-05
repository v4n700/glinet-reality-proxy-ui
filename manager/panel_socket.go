package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

func (s store) runService(ctx context.Context, socket string) error {
	if socket == "" {
		s.schedule(ctx)
		return nil
	}
	listener, err := listenPanel(socket)
	if err != nil {
		return err
	}
	var serving sync.WaitGroup
	serving.Go(func() { s.servePanel(ctx, listener) })
	s.schedule(ctx)
	_ = listener.Close()
	serving.Wait()
	if s.tunnel != nil {
		s.tunnel.close()
	}
	return nil
}

func listenPanel(path string) (*net.UnixListener, error) {
	if err := checkPrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSocket == 0 || !ownedByService(info) {
			return nil, os.ErrExist
		}
		conn, dialErr := net.DialTimeout("unix", path, time.Second)
		if dialErr == nil {
			_ = conn.Close()
			return nil, os.ErrExist
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, dialErr
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}

func (s store) servePanel(ctx context.Context, listener net.Listener) {
	var requests sync.WaitGroup
	defer requests.Wait()
	slots := make(chan struct{}, 8)
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			requests.Go(func() {
				defer func() { <-slots }()
				defer conn.Close()
				s.handlePanelConn(ctx, conn)
			})
		default:
			_ = conn.Close()
		}
	}
}

func (s store) handlePanelConn(ctx context.Context, conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	reader := bufio.NewReaderSize(conn, panelRequestSize+1)
	line, err := reader.ReadSlice('\n')
	defer clear(line)
	reply := panelReply{Error: "invalid-settings"}
	if err == nil && len(line) > 1 {
		reply = runPanel(ctx, s, bytes.NewReader(line[:len(line)-1]))
	}
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_ = json.NewEncoder(conn).Encode(reply)
}
