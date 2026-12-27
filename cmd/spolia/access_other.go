//go:build !unix

package main

// mayWrite does not know here; a download says so itself.
func mayWrite(string) error { return nil }
