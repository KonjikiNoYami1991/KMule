package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"kmule/internal/engine"
)

// Speed is what the tray shows of a KMule.
type Speed struct {
	Down, Up int64
	OK       bool
	SignIn   bool // the server answers, and wants a password first
}

func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Host
	}
	return u
}

// watch follows the KMules in use while the window may be hidden: speeds
// for the tray, and finished downloads to announce.
func (a *App) watch(ctx context.Context) {
	last := map[string]int64{}
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for {
		a.look(ctx, last)
		select {
		case <-ctx.Done():
			return
		case <-a.lookc:
		case <-tick.C:
		}
	}
}

// lookSoon has the KMules asked now instead of at the next turn: the user
// has just signed in, or chosen another one.
func (a *App) lookSoon() {
	select {
	case a.lookc <- struct{}{}:
	default:
	}
}

// TrayChanged tells when TrayLines may say something new.
func (a *App) TrayChanged() <-chan struct{} { return a.trayc }

func (a *App) look(ctx context.Context, last map[string]int64) {
	c := a.conf.get()
	seen := map[string]Speed{}
	if eng := a.local.engine(); eng != nil {
		ov := eng.Overview()
		seen[LocalID] = Speed{Down: ov.DownloadSpeed, Up: ov.UploadSpeed, OK: true}
		since, known := last[LocalID]
		if !known {
			since = -1
		}
		at, events := eng.Events(since)
		last[LocalID] = at
		a.announce(c, "", events)
	} else {
		delete(last, LocalID)
	}
	if r, ok := a.remote(c.Active); ok {
		if s, err := a.session(r.ID); err == nil && !s.hasPassword() {
			seen[r.ID] = Speed{SignIn: true}
		} else if err == nil {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			sp, at, events, known := a.askRemote(ctx, s, last[r.ID])
			cancel()
			seen[r.ID] = sp
			if known {
				if last[r.ID] != 0 {
					a.announce(c, r.Name, events)
				}
				last[r.ID] = at
			}
		}
	}
	a.mu.Lock()
	a.speeds = seen
	a.mu.Unlock()
	select {
	case a.trayc <- struct{}{}:
	default:
	}
}

func (a *App) askRemote(ctx context.Context, s *session, since int64) (sp Speed, at int64, events []engine.Event, known bool) {
	ans, err := s.call(ctx, "GET", "/api/overview", nil)
	if err != nil || ans.code != 200 {
		sp.SignIn = err == nil && ans.code == 401
		return
	}
	var ov struct {
		Down int64 `json:"download_speed"`
		Up   int64 `json:"upload_speed"`
	}
	if json.Unmarshal(ans.body, &ov) != nil {
		return
	}
	sp = Speed{Down: ov.Down, Up: ov.Up, OK: true}
	path := "/api/events"
	if since != 0 {
		path += "?since=" + strconv.FormatInt(since, 10)
	}
	ans, err = s.call(ctx, "GET", path, nil)
	var out struct {
		Last   int64
		Events []engine.Event
	}
	if err != nil || ans.code != 200 || json.Unmarshal(ans.body, &out) != nil {
		return // an older KMule has no events: no announcements from it
	}
	return sp, out.Last, out.Events, true
}

// announce tells of finished downloads, in one message if they are many.
func (a *App) announce(c Config, where string, events []engine.Event) {
	if !c.Notify {
		return
	}
	var names []string
	for _, ev := range events {
		if ev.Kind == "completed" {
			names = append(names, ev.Name)
		}
	}
	title := a.Text("desk_done")
	if where != "" { // the file is there, not here
		title += " · " + where
	}
	switch {
	case len(names) > 3:
		a.desk.Notify(title, a.Text("desk_done_n", len(names)))
	default:
		for _, n := range names {
			a.desk.Notify(title, cut(n, 200))
		}
	}
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// TrayLines describes the KMules in use, one line each.
func (a *App) TrayLines() []string {
	c := a.conf.get()
	a.mu.Lock()
	defer a.mu.Unlock()
	line := func(name string, id string) string {
		sp, asked := a.speeds[id]
		switch {
		case !asked:
			return name + ": …"
		case sp.SignIn:
			return name + ": " + a.Text("desk_signin")
		case !sp.OK:
			return name + ": " + a.Text("desk_silent")
		}
		return fmt.Sprintf("%s: ↓ %s  ↑ %s", name, rate(sp.Down), rate(sp.Up))
	}
	var out []string
	if a.local.engine() != nil {
		out = append(out, line(a.Text("desk_here"), LocalID))
	}
	for _, r := range c.Remotes {
		if r.ID == c.Active {
			out = append(out, line(cut(r.Name, 30), r.ID))
		}
	}
	return out
}

func rate(n int64) string {
	v, i := float64(n), 0
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B/s", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
