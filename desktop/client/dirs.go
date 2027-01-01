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
