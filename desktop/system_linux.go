package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// HasTray asks the session whether something shows tray icons: GNOME, for
// one, needs an extension for it.
func (d *desk) HasTray() bool {
	c, err := dbus.SessionBus() // shared, never closed
	if err != nil {
		return false
	}
	var has bool
	err = c.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&has)
	return err == nil && has
}

func (d *desk) Open(path string) error { return run("xdg-open", path) }

const desktopFile = "kmule-desktop.desktop"

func (d *desk) Ed2k() (supported, ours bool) {
	if _, err := exec.LookPath("xdg-mime"); err != nil {
		return false, false
	}
	return true, ed2kHandler() == desktopFile
}

func ed2kHandler() string {
	out, _ := exec.Command("xdg-mime", "query", "default", "x-scheme-handler/ed2k").Output()
	return strings.TrimSpace(string(out))
}

// SetEd2k writes the client's menu entry, which says it opens ed2k links,
// and makes it the one in use, or gives the links back.
func (d *desk) SetEd2k(on bool, previous string) (string, error) {
	if !on {
		if ed2kHandler() == desktopFile && previous != "" {
			return "", exec.Command("xdg-mime", "default", previous, "x-scheme-handler/ed2k").Run()
		}
		err := os.Remove(filepath.Join(dataHome(), "applications", desktopFile))
		if os.IsNotExist(err) {
			err = nil
		}
		return "", err
	}
	now := ed2kHandler()
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	apps, icons := filepath.Join(dataHome(), "applications"), filepath.Join(dataHome(), "icons", "hicolor", "256x256", "apps")
	for _, dir := range []string{apps, icons} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(icons, "kmule-desktop.png"), icon, 0o644); err != nil {
		return "", err
	}
	quoted := `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`).Replace(exe) + `"`
	entry := "[Desktop Entry]\nType=Application\nName=KMule\nComment=eDonkey and Kad client\nExec=" + quoted + " --link %u\nIcon=kmule-desktop\nTerminal=false\nCategories=Network;P2P;\nMimeType=x-scheme-handler/ed2k;\nStartupWMClass=kmule-desktop\n"
	if err := os.WriteFile(filepath.Join(apps, desktopFile), []byte(entry), 0o644); err != nil {
		return "", err
	}
	exec.Command("update-desktop-database", apps).Run() // not everywhere, and not needed everywhere
	if now == desktopFile {
		now = previous
	}
	return now, exec.Command("xdg-mime", "default", desktopFile, "x-scheme-handler/ed2k").Run()
}

func dataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share")
}
