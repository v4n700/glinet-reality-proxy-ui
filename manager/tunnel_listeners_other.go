//go:build !linux

package main

func ownsProbeListener(_, _ int) bool { return true }
