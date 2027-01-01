//go:build !windows

package main

const defaultListen = ":4711"

func defaultData() string { return "/var/lib/kmule" }

// openInterface does nothing on a server.
func openInterface(listen string) {}

// startFailed has nothing to add on a server: the error is in the log.
func startFailed(listen string) {}
