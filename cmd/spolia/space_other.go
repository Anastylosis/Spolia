//go:build !linux && !darwin && !windows

package main

func freeSpace(string) int64 { return -1 }
