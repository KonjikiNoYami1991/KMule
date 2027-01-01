//go:build windows

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
)

// On a desktop the web interface answers this computer only, unless -listen
// says otherwise.
const defaultListen = "127.0.0.1:4711"

// defaultData is a folder beside the program, so a trial leaves nothing
// elsewhere on the disk.
func defaultData() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "data")
	}
	return "data"
}

// openInterface shows the web interface in the default browser.
// KMULE_NO_BROWSER=1 keeps it from doing so.
func openInterface(listen string) {
	if os.Getenv("KMULE_NO_BROWSER") != "" {
		return
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	exec.Command("rundll32", "url.dll,FileProtocolHandler", "http://"+net.JoinHostPort(host, port)+"/").Start()
}
