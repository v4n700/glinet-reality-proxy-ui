//go:build !linux

package main

import "os"

func ownedByService(os.FileInfo) bool { return true }

func openStateFile(path string) (*os.File, error) { return os.Open(path) }
