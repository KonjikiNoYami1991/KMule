package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Desktop is what the client asks of the system it runs on. main gives the
// real one; tests give their own.
type Desktop interface {
	PickFolder(title, start string) (string, error)
	Reveal(path string) error // shows a file in its folder
	Open(path string) error
	Show() // brings the window to the front
	Quit()
	Notify(title, body string)
	SetTitle(title string)
	Autostart(on bool) error
	AutostartOn() bool
	Ed2k() (supported, ours bool)
	SetEd2k(on bool, previous string) (old string, err error)
	HasTray() bool
}

// Passwords keeps the passwords of servers.
type Passwords interface {
	Get(id string) (string, error)
	Set(id, password string) error
	Delete(id string) error
}

// App is the client.
type App struct {
	desk  Desktop
	pass  Passwords
	conf  *store
	local *Local
	texts texts
	media media

	mu       sync.Mutex
	sessions map[string]*session
	links    []Link
	linkErrs []string
	rev      int // grows when the page has something new to look at
	revc     chan struct{}
	speeds   map[string]Speed
	lookc    chan struct{} // ask the KMules now
	trayc    chan struct{} // the tray has something new to say
	quitting bool
}

// New opens the client's data in dir.
func New(dir string, portable bool, desk Desktop, pass Passwords) (*App, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	conf, err := openStore(filepath.Join(dir, "desktop.json"))
	if err != nil {
		return nil, err
	}
	a := &App{desk: desk, pass: pass, conf: conf, sessions: map[string]*session{}, revc: make(chan struct{}), speeds: map[string]Speed{}, lookc: make(chan struct{}, 1), trayc: make(chan struct{}, 1),
		local: &Local{dir: dir, portable: portable, state: "off"}}
	return a, nil
}

// SetDesktop gives the client its desktop, which needs the client to exist.
func (a *App) SetDesktop(d Desktop) { a.desk = d }

// Config returns what is remembered now.
func (a *App) Config() Config { return a.conf.get() }

// UpdateConfig changes what is remembered.
func (a *App) UpdateConfig(f func(*Config)) error { return a.conf.update(f) }

// Run starts the local KMule if it is meant to run, and watches the ones in
// use until ctx ends.
func (a *App) Run(ctx context.Context) {
	if c := a.conf.get(); c.LocalRun {
		go func() { a.local.start(c); a.changed() }()
	}
	go a.watch(ctx)
}

// Stop ends the local KMule, saving its state.
func (a *App) Stop() { a.local.stop() }

// changed wakes the page.
func (a *App) changed() {
	a.mu.Lock()
	a.rev++
	close(a.revc)
	a.revc = make(chan struct{})
	a.mu.Unlock()
	a.lookSoon()
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *App) remote(id string) (Remote, bool) {
	for _, r := range a.conf.get().Remotes {
		if r.ID == id {
			return r, true
		}
	}
	return Remote{}, false
}

// session returns the session of a server, with its remembered password.
func (a *App) session(id string) (*session, error) {
	r, ok := a.remote(id)
	if !ok {
		return nil, errors.New("this server is no longer in the list")
	}
	a.mu.Lock()
	s := a.sessions[id]
	a.mu.Unlock()
	if s != nil {
		return s, nil
	}
	password := ""
	if r.Remember {
		password, _ = a.pass.Get(id) // the key store may ask the user, so no lock is held
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[id]; s != nil {
		return s, nil
	}
	s = newSession(r, password)
	a.sessions[id] = s
	return s, nil
}

func (a *App) dropSession(id string) {
	a.mu.Lock()
	s := a.sessions[id]
	delete(a.sessions, id)
	delete(a.speeds, id)
	a.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// setActive chooses the KMule the window shows.
func (a *App) setActive(id string) error {
	if id != LocalID {
		if _, ok := a.remote(id); !ok {
			return errors.New("this server is no longer in the list")
		}
	}
	if err := a.conf.update(func(c *Config) { c.Active = id }); err != nil {
		return err
	}
	a.desk.SetTitle(a.Title())
	a.changed()
	return nil
}

// Title names the KMule shown, so that the taskbar tells it too.
func (a *App) Title() string {
	c := a.conf.get()
	switch {
	case c.Active == LocalID:
		return "KMule · " + a.Text("desk_here")
	case c.Active != "":
		if r, ok := a.remote(c.Active); ok {
			return "KMule · " + r.Name + " (" + hostOf(r.URL) + ")"
		}
	}
	return "KMule"
}

// OfferLinks puts links from outside before the user. Nothing is added
// until they say yes in the window.
func (a *App) OfferLinks(texts ...string) {
	a.mu.Lock()
	for _, t := range texts {
		l, err := ParseLink(t)
		switch {
		case err != nil:
			a.linkErrs = append(a.linkErrs, err.Error())
			if len(a.linkErrs) > 5 {
				a.linkErrs = a.linkErrs[1:]
			}
		case len(a.links) < maxLinks:
			known := false
			for _, old := range a.links {
				known = known || old.Link == l.Link
			}
			if !known {
				a.links = append(a.links, l)
			}
		}
	}
	a.mu.Unlock()
	a.desk.Show()
	a.changed()
}

// Platform names the system for the page.
func Platform() string { return runtime.GOOS }

const watchEvery = 5 * time.Second
