package main

func (d *desk) HasTray() bool { return true }

func (d *desk) Open(path string) error { return run("open", "--", path) }

// Ed2k: macOS reads the kinds of link from the program's bundle, and has no
// setting of its own to change who opens them.
func (d *desk) Ed2k() (supported, ours bool) { return false, false }

func (d *desk) SetEd2k(bool, string) (string, error) { return "", nil }
