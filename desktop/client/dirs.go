package client

import (
	"os"
	"path/filepath"
	"runtime"
)

var appFolder = map[bool]string{true: "kmule", false: "KMule"}[runtime.GOOS == "linux"]

func userDataBase() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "windows": // not the roaming folder: downloads in progress are large
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return d, nil
		}
		return filepath.Join(home, "AppData", "Local"), nil
	case "darwin":
		return filepath.Join(home, "Library", "Application Support"), nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d, nil
	}
	return filepath.Join(home, ".local", "share"), nil
}

// firstIncoming is where finished files go until the user chooses: a place
// one finds without looking for it.
func firstIncoming() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Downloads", "KMule")
}

// pickFrom is where a folder dialog opens: the folder written in the page,
// or the closest one above it that exists, or the one of finished files.
// Left to itself the system may open on its own folder.
func (a *App) pickFrom(path string) string {
	tries := []string{path}
	if eng := a.local.engine(); eng != nil {
		tries = append(tries, eng.GetSettings().IncomingDir)
	}
	home, _ := os.UserHomeDir()
	for _, p := range append(tries, filepath.Join(home, "Downloads")) {
		for filepath.IsAbs(p) {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				return p
			}
			up := filepath.Dir(p)
			if up == p || filepath.Dir(up) == up { // a bare drive or / helps nobody
				break
			}
			p = up
		}
	}
	return home
}
