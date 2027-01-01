//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
)

func run(name string, args ...string) error {
	c := exec.Command(name, args...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "kmule:", err)
	os.Exit(1)
}

// checkSystem has nothing to check: the loader names a missing library itself.
func (d *desk) checkSystem() {}
