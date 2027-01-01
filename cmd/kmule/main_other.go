//go:build !windows

package main

const defaultListen = ":4711"

func defaultData() string { return "/var/lib/kmule" }

// openInterface does nothing on a server.
func openInterface(listen string) {}
