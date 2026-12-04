//go:build !linux

package main

import "context"

func attachPackagedTunnel(context.Context, *store, string) {}
