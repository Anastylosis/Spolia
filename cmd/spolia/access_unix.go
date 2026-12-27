//go:build unix

package main

import (
	"errors"

	"golang.org/x/sys/unix"
)

// mayWrite asks whether files can be made in dir, without making one.
func mayWrite(dir string) error {
	if unix.Access(dir, unix.W_OK|unix.X_OK) != nil {
		return errors.New("no permission to write there")
	}
	return nil
}
