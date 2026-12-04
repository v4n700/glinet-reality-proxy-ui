//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"flint-reality/subscriptions/dohrelay"
)

func serveTVDoH(args []string) error {
	if len(args) != 4 || (args[0] != "127.0.0.1" && args[0] != "0.0.0.0") {
		return errors.New("invalid DoH server arguments")
	}
	for _, port := range args[1:3] {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number < 1024 {
			return errors.New("invalid DoH port")
		}
	}
	lifetime, err := strconv.Atoi(args[3])
	if err != nil || lifetime < 5 || lifetime > 135 {
		return errors.New("invalid DoH lifetime")
	}
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, time.Duration(lifetime)*time.Second)
	defer cancel()
	relay, err := dohrelay.Start(ctx, net.JoinHostPort(args[0], args[1]), args[2], tvDoHProvider)
	if err != nil {
		return err
	}
	defer relay.Close()
	fmt.Println("DOH_READY")
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-relay.Done():
			if ctx.Err() != nil {
				return nil
			}
			return errors.New("DoH relay stopped")
		case <-ticker.C:
			counters := relay.Counters()
			fmt.Printf("DOH_COUNTS %d %d %d %d %d\n", counters.Received, counters.UpstreamOK,
				counters.UpstreamError, counters.Writes, counters.Busy)
		}
	}
}
