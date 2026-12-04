//go:build !linux || !realitylab

package main

import "context"

func runLabCommand(context.Context, []string) (bool, error) {
	return false, nil
}
