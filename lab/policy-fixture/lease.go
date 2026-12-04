//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func startLeaseWatchdog(args []string) error {
	if len(args) != 9 {
		return errors.New("invalid policy lease arguments")
	}
	lease := filepath.Clean(args[0])
	scratch := filepath.Dir(lease)
	if filepath.Base(lease) != "lease" || filepath.Dir(scratch) != "/tmp" {
		return errors.New("invalid policy lease directory")
	}
	matches, err := filepath.Match("glinet-reality-policy.??????", filepath.Base(scratch))
	if err != nil || !matches {
		return errors.New("invalid policy trial directory")
	}
	log, err := os.OpenFile(filepath.Join(lease, "watchdog.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	command := exec.Command("/bin/sh", append([]string{filepath.Join(scratch, "lease.sh"), "watch"}, args...)...)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.Stdout, command.Stderr = log, log
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
