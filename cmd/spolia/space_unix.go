//go:build linux || darwin

package main

import "golang.org/x/sys/unix"

// freeSpace is what the person may still write to dir's disk, or -1.
func freeSpace(dir string) int64 {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize) //nolint:unconvert // differs by system
}
