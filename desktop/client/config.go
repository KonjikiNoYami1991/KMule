// Package client is the desktop client without its window: the choice
// between the KMule of this computer and those on servers, the calls to
// them, and what is remembered. It can be tested without a desktop.
package client

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// LocalID names the KMule that runs inside the client.
const LocalID = "local"

// Remote is a KMule on a server.
type Remote struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"` // scheme://host:port
	// Pin is the fingerprint of a certificate that no authority signed, as
	// the user accepted it. Empty means that the system must trust it.
	Pin      string `json:"pin,omitempty"`
	Remember bool   `json:"remember"` // the password is in the system's key store
}

// Config is what the client remembers, apart from passwords.
type Config struct {
	Remotes    []Remote `json:"remotes"`
	Active     string   `json:"active"`    // LocalID, the ID of a remote, or "" before the first choice
	LocalRun   bool     `json:"local_run"` // the local KMule starts with the client
	WebOn      bool     `json:"web_on"`    // the local KMule also answers browsers and the *arr programs
	WebLAN     bool     `json:"web_lan"`   // from other computers too
	WebPort    int      `json:"web_port"`
	KeepOpen   bool     `json:"keep_open"` // closing the window leaves the client running
	Notify     bool     `json:"notify"`
	Language   string   `json:"language"`
	Theme      string   `json:"theme"`     // "dark", "light" or "system"; empty is dark
	TrayTold   bool     `json:"tray_told"` // the user was told where the client goes when closed
	OldEd2k    string   `json:"old_ed2k,omitempty"`
	WinX       int      `json:"win_x"`
	WinY       int      `json:"win_y"`
	WinW       int      `json:"win_w"`
	WinH       int      `json:"win_h"`
	WinMax     bool     `json:"win_max"`
	WinPlaced  bool     `json:"win_placed"`
	StartQuiet bool     `json:"start_quiet"` // at login, start without the window
}

type store struct {
	mu   sync.Mutex
	path string
	c    Config
}

func openStore(path string) (*store, error) {
	s := &store{path: path, c: Config{KeepOpen: true, Notify: true, WebPort: 4711, StartQuiet: true}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	return s, json.Unmarshal(b, &s.c)
}

func (s *store) get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.c
	c.Remotes = append([]Remote(nil), s.c.Remotes...)
	return c
}

func (s *store) update(f func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.c)
	b, err := json.MarshalIndent(s.c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// DataDir is where the client keeps everything: a folder "data" beside the
// program if there is one (the portable way, as in the trial package), or
// the user's own folder for program data.
func DataDir() (dir string, portable bool, err error) {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Join(filepath.Dir(exe), "data")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir, true, nil
		}
	}
	base, err := userDataBase()
	if err != nil {
		return "", false, err
	}
	return filepath.Join(base, appFolder), false, nil
}
