package client

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"kmule/internal/engine"
	"kmule/internal/web"
)

// Local is the KMule inside the client. Its interface is called in the
// process, with no port and no password; a port for browsers and for the
// *arr programs is opened only if the user asks.
type Local struct {
	dir      string
	portable bool

	op sync.Mutex // one start or stop at a time

	mu    sync.Mutex
	state string // "off", "starting", "on", "stopping", "error"
	err   string
	eng   *engine.Engine
	ui    *web.Server
	owner http.Handler
	web   *web.Listener
	webEr string
}

// LocalStatus tells the page how the local KMule is.
type LocalStatus struct {
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	Dir    string `json:"dir"`
	WebErr string `json:"web_error,omitempty"`
	WebUp  bool   `json:"web_up"`
	Setup  string `json:"setup,omitempty"` // code a browser asks for while there is no password
}

func (l *Local) status() LocalStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := LocalStatus{State: l.state, Error: l.err, Dir: l.dir, WebErr: l.webEr, WebUp: l.web != nil}
	if l.web != nil {
		st.Setup = l.ui.SetupCode()
	}
	return st
}

func (l *Local) set(state, err string) {
	l.mu.Lock()
	l.state, l.err = state, err
	l.mu.Unlock()
}

func (l *Local) start(c Config) error {
	l.op.Lock()
	defer l.op.Unlock()
	l.mu.Lock()
	if l.state == "on" {
		l.mu.Unlock()
		return nil
	}
	l.state, l.err = "starting", ""
	l.mu.Unlock()
	err := l.startLocked()
	if err != nil {
		l.set("error", err.Error())
		return err
	}
	l.set("on", "")
	l.applyWebLocked(c)
	return nil
}

func (l *Local) startLocked() error {
	if _, err := os.Stat(filepath.Join(l.dir, "engine.json")); errors.Is(err, os.ErrNotExist) && !l.portable && os.Getenv("KMULE_INCOMING_DIR") == "" {
		if dir := firstIncoming(); dir != "" {
			os.Setenv("KMULE_INCOMING_DIR", dir) // read once, by a KMule that has no settings yet
			defer os.Unsetenv("KMULE_INCOMING_DIR")
		}
	}
	eng, err := engine.Open(l.dir)
	if err != nil {
		return err
	}
	ui, err := web.New(eng, l.dir)
	if err != nil {
		return err
	}
	if err := eng.Start(); err != nil {
		return err
	}
	l.mu.Lock()
	l.eng, l.ui, l.owner = eng, ui, ui.OwnerHandler()
	l.mu.Unlock()
	return nil
}

func (l *Local) stop() {
	l.op.Lock()
	defer l.op.Unlock()
	l.mu.Lock()
	eng, ln := l.eng, l.web
	l.eng, l.ui, l.owner, l.web, l.webEr = nil, nil, nil, nil, ""
	if eng != nil {
		l.state = "stopping"
	} else {
		l.state, l.err = "off", ""
	}
	l.mu.Unlock()
	if eng == nil {
		return
	}
	if ln != nil {
		ln.Close()
	}
	eng.Stop()
	l.set("off", "")
}

func (l *Local) applyWeb(c Config) {
	l.op.Lock()
	defer l.op.Unlock()
	l.applyWebLocked(c)
}

func (l *Local) applyWebLocked(c Config) {
	l.mu.Lock()
	ui, old := l.ui, l.web
	l.web, l.webEr = nil, ""
	l.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if ui == nil || !c.WebOn {
		return
	}
	host := "127.0.0.1"
	if c.WebLAN {
		host = ""
	}
	ln, err := ui.Listen(net.JoinHostPort(host, fmt.Sprint(c.WebPort)), ui.Handler())
	l.mu.Lock()
	if err != nil {
		l.webEr = err.Error()
	} else {
		l.web = ln
	}
	l.mu.Unlock()
}

func (l *Local) handler() http.Handler {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.owner
}

func (l *Local) engine() *engine.Engine {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.eng
}
