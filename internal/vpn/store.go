package vpn

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Profile is one imported .ovpn file. The file and the password are kept in
// separate files that only KMule's user and root can read.
type Profile struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Enabled  bool      `json:"enabled"`
	User     string    `json:"user"`
	HasPass  bool      `json:"has_pass"`
	Remotes  []Remote  `json:"remotes"`
	Dropped  []string  `json:"dropped"`
	Imported time.Time `json:"imported"`
}

// Settings are the user's choices. Profiles are tried in list order; the
// first enabled one is the preferred tunnel.
type Settings struct {
	Enabled bool `json:"enabled"`
	// The kill switch is on unless the user turns it off: without it, KMule
	// goes on over the plain connection whenever no tunnel is up.
	NoKillSwitch bool `json:"no_kill_switch"`
	// Return to the preferred profile only after it answered for this long
	// without a miss, and never before this long on the current one.
	StableMinutes  int       `json:"stable_minutes"`
	MinStayMinutes int       `json:"min_stay_minutes"`
	CheckTargets   []string  `json:"check_targets"` // "ip:port" reached through the tunnel to see that it carries traffic
	ReturnNow      int64     `json:"return_now"`    // set to the current time to ask for an immediate return
	Profiles       []Profile `json:"profiles"`
}

// Event is a line of the tunnel's history.
type Event struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
}

// Status is what the helper reports.
type Status struct {
	Time       time.Time `json:"time"`
	State      string    `json:"state"` // off, connecting, up, waiting, unavailable
	Active     string    `json:"active"`
	Since      time.Time `json:"since"`
	TunIP      string    `json:"tun_ip"`
	DNS        []string  `json:"dns"`
	Generation int       `json:"generation"` // grows each time the tunnel changes
	KillSwitch bool      `json:"kill_switch"`
	Problem    string    `json:"problem"`
	ReturnInfo string    `json:"return_info"`
	ReturnAt   time.Time `json:"return_at"`
	Events     []Event   `json:"events"`
}

// Fresh reports whether the helper wrote the status a moment ago.
func (s *Status) Fresh() bool { return time.Since(s.Time) < 15*time.Second }

// Store keeps profiles and settings under <data>/vpn.
type Store struct {
	mu  sync.Mutex
	dir string
}

func Open(dataDir string) (*Store, error) {
	s := &Store{dir: filepath.Join(dataDir, "vpn")}
	return s, os.MkdirAll(s.dir, 0o700)
}

func (s *Store) Dir() string                  { return s.dir }
func (s *Store) profilePath(id string) string { return filepath.Join(s.dir, id+".ovpn") }
func (s *Store) authPath(id string) string    { return filepath.Join(s.dir, id+".auth") }

func defaults(set *Settings) {
	if set.StableMinutes < 1 {
		set.StableMinutes = 30
	}
	if set.MinStayMinutes < 1 {
		set.MinStayMinutes = 30
	}
	if len(set.CheckTargets) == 0 {
		set.CheckTargets = []string{"1.1.1.1:443", "9.9.9.9:443"}
	}
	if set.Profiles == nil {
		set.Profiles = []Profile{}
	}
}

// Load returns the settings; a missing file gives the defaults.
func (s *Store) Load() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() Settings {
	var set Settings
	if b, err := os.ReadFile(filepath.Join(s.dir, "settings.json")); err == nil {
		json.Unmarshal(b, &set)
	}
	defaults(&set)
	if !Supported {
		// No helper exists here: a setting left in the file must not block
		// the network, nor look like protection.
		set.Enabled = false
	}
	return set
}

func (s *Store) save(set Settings) error {
	b, _ := json.MarshalIndent(set, "", "  ")
	tmp := filepath.Join(s.dir, "settings.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, "settings.json"))
}

// Update changes the settings under the lock.
func (s *Store) Update(change func(*Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.load()
	if err := change(&set); err != nil {
		return err
	}
	if set.StableMinutes > 24*60 || set.MinStayMinutes > 24*60 {
		return errors.New("times are limited to one day")
	}
	defaults(&set)
	return s.save(set)
}

// Import checks an .ovpn file and adds it as the last profile.
func (s *Store) Import(name, ovpn, user, pass string) (*Profile, error) {
	clean, err := Sanitize(ovpn)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return nil, errors.New("give the profile a name of at most 60 characters")
	}
	if strings.ContainsAny(user+pass, "\r\n") {
		return nil, errors.New("user name and password cannot contain line breaks")
	}
	if clean.NeedsAuth && (user == "" || pass == "") {
		return nil, errors.New("this profile asks for a user name and a password: enter the service credentials of the provider")
	}
	id := make([]byte, 6)
	rand.Read(id)
	p := Profile{ID: hex.EncodeToString(id), Name: name, Enabled: true, User: user, HasPass: pass != "",
		Remotes: clean.Remotes, Dropped: clean.Dropped, Imported: time.Now()}
	if err := os.WriteFile(s.profilePath(p.ID), []byte(ovpn), 0o600); err != nil {
		return nil, err
	}
	if user != "" {
		if err := os.WriteFile(s.authPath(p.ID), []byte(user+"\n"+pass+"\n"), 0o600); err != nil {
			return nil, err
		}
	}
	return &p, s.Update(func(set *Settings) error {
		if len(set.Profiles) >= 20 {
			return errors.New("at most 20 profiles")
		}
		set.Profiles = append(set.Profiles, p)
		return nil
	})
}

// Remove deletes a profile with its file and password.
func (s *Store) Remove(id string) error {
	return s.Update(func(set *Settings) error {
		for i, p := range set.Profiles {
			if p.ID == id {
				set.Profiles = append(set.Profiles[:i], set.Profiles[i+1:]...)
				os.Remove(s.profilePath(id))
				os.Remove(s.authPath(id))
				return nil
			}
		}
		return errors.New("no such profile")
	})
}

// Status reads what the helper last reported.
func (s *Store) Status() Status {
	var st Status
	if b, err := os.ReadFile(filepath.Join(s.dir, "status.json")); err == nil {
		json.Unmarshal(b, &st)
	}
	if st.Events == nil {
		st.Events = []Event{}
	}
	return st
}
