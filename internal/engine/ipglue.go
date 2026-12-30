package engine

import (
	"errors"
	"os"
	"time"

	"kmule/internal/ipfilter"
)

const defaultIPFilterURL = "https://upd.emule-security.org/ipfilter.zip"

// IPFilterStatus is what the interface shows about the IP filter.
type IPFilterStatus struct {
	Enabled  bool      `json:"enabled"`
	Ranges   int       `json:"ranges"`
	Blocked  int64     `json:"blocked"`
	Updated  time.Time `json:"updated"`
	Updating bool      `json:"updating"`
	Error    string    `json:"error"`
}

// blocked reports whether the IP filter forbids talking to addr ("ip" or
// "ip:port"). Addresses of the local network are never filtered.
func (e *Engine) blocked(addr string) bool { return e.ipf.BlockedAddr(addr) }

func (e *Engine) ipfilterPath() string { return e.path("ipfilter.bin") }

// applyIPFilter puts the saved list in force with the current level, or
// empties the filter when it is switched off.
func (e *Engine) applyIPFilter() {
	e.mu.Lock()
	off, level, ranges := e.set.IPFilterOff, e.set.IPFilterLevel, e.ipRanges
	e.mu.Unlock()
	if off {
		e.ipf.Set(nil, 0)
		return
	}
	e.ipf.Set(ranges, level)
}

// UpdateIPFilter downloads the list now.
func (e *Engine) UpdateIPFilter() error {
	e.mu.Lock()
	url := e.set.IPFilterURL
	if e.ipUpdating {
		e.mu.Unlock()
		return errors.New("an update is already running")
	}
	e.ipUpdating = true
	e.mu.Unlock()
	ranges, err := func() ([]ipfilter.Range, error) {
		data, err := e.fetch(url, 200<<20)
		if err != nil {
			return nil, err
		}
		list, err := ipfilter.Unpack(data)
		if err != nil {
			return nil, err
		}
		return ipfilter.Parse(list)
	}()
	e.mu.Lock()
	e.ipUpdating = false
	if err != nil {
		e.ipError = err.Error()
		e.mu.Unlock()
		e.Logf("IP filter: update from %s failed: %v", url, err)
		return err
	}
	e.ipRanges, e.ipError, e.ipUpdated = ranges, "", time.Now()
	e.mu.Unlock()
	e.applyIPFilter()
	var all ipfilter.Filter
	all.Set(ranges, 256)
	if err := all.Save(e.ipfilterPath()); err != nil {
		e.Logf("IP filter: cannot save the list: %v", err)
	}
	e.Logf("IP filter: list updated, %d ranges, %d in force", len(ranges), e.ipf.Ranges())
	return nil
}

// ipfilterLoop loads the saved list at start and keeps it fresh.
func (e *Engine) ipfilterLoop() {
	if ranges, err := ipfilter.Load(e.ipfilterPath()); err == nil {
		e.mu.Lock()
		e.ipRanges = ranges
		if st, err := os.Stat(e.ipfilterPath()); err == nil {
			e.ipUpdated = st.ModTime()
		}
		e.mu.Unlock()
		e.applyIPFilter()
		e.Logf("IP filter: %d ranges in force", e.ipf.Ranges())
	}
	wait := 5 * time.Second
	for {
		select {
		case <-e.stop:
			return
		case <-time.After(wait):
		}
		wait = time.Hour
		e.mu.Lock()
		due := !e.set.IPFilterOff && e.set.IPFilterURL != "" && time.Since(e.ipUpdated) > time.Duration(e.set.IPFilterDays)*24*time.Hour
		e.mu.Unlock()
		if due {
			e.UpdateIPFilter() // a failure is logged and tried again in an hour
		}
	}
}

// IPFilter returns the filter's state.
func (e *Engine) IPFilter() IPFilterStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return IPFilterStatus{Enabled: !e.set.IPFilterOff, Ranges: e.ipf.Ranges(), Blocked: e.ipf.Hits(),
		Updated: e.ipUpdated, Updating: e.ipUpdating, Error: e.ipError}
}
