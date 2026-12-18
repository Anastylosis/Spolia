//go:build !windows

package main

import "io"

func enableVT(io.Writer) bool { return true }
