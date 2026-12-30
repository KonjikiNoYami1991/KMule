package engine

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"kmule/internal/ed2k"
)

// What the owner decided about each shared file: its priority in the
// upload queue and PowerShare. The idea of PowerShare comes from the ZZUL
// and MorphXT mods: clients that ask for a PowerShare file are served
// before everyone else, so that a file the owner wants out is spread
// first. Here it can also end by itself once the file has been uploaded
// a set number of times its size.

// sharePref is kept by file hash, so it survives a rename or a move.
type sharePref struct {
	Priority   string  `json:"priority,omitempty"`   // verylow, low, "" (normal), high, release
	PowerShare string  `json:"powershare,omitempty"` // "", on, until
	Times      float64 `json:"times,omitempty"`      // with until: PowerShare lasts while less than this many times the file's size was uploaded
	Uploaded   int64   `json:"uploaded,omitempty"`   // bytes of the file uploaded, over all time
}

// prioFactor is what a file's priority multiplies the score of the
// clients asking for it by: eMule's figures.
func prioFactor(p string) float64 {
	switch p {
	case "verylow":
		return 0.2
	case "low":
		return 0.6
	case "high":
		return 0.9
	case "release":
		return 1.8
	}
	return 0.7
}

func validPrio(p string) bool {
	switch p {
	case "verylow", "low", "", "normal", "high", "release":
		return true
	}
	return false
}

func (e *Engine) loadSharePrefs() {
	e.sharePrefs = map[ed2k.Hash]*sharePref{}
	b, err := os.ReadFile(e.path("sharedfiles.json"))
	if err != nil {
		return
	}
	var in map[string]*sharePref
	if json.Unmarshal(b, &in) != nil {
		return
	}
	for k, v := range in {
		var h ed2k.Hash
		if raw, err := hex.DecodeString(k); err == nil && len(raw) == len(h) && v != nil {
			copy(h[:], raw)
			e.sharePrefs[h] = v
		}
	}
}

func (e *Engine) saveSharePrefs() {
	e.mu.Lock()
	if !e.prefsDirty {
		e.mu.Unlock()
		return
	}
	out := make(map[string]sharePref, len(e.sharePrefs))
	for h, v := range e.sharePrefs {
		if *v != (sharePref{}) {
			out[hex.EncodeToString(h[:])] = *v
		}
	}
	e.prefsDirty = false
	e.mu.Unlock()
	if b, err := json.Marshal(out); err == nil {
		writeFileAtomic(e.path("sharedfiles.json"), b, 0o600)
	}
}

func (e *Engine) sharePrefLocked(h ed2k.Hash) *sharePref {
	p := e.sharePrefs[h]
	if p == nil {
		p = &sharePref{}
		e.sharePrefs[h] = p
	}
	return p
}

// powerSharedLocked says whether a file is PowerShared right now.
func (e *Engine) powerSharedLocked(h ed2k.Hash) bool {
	p := e.sharePrefs[h]
	if p == nil {
		return false
	}
	switch p.PowerShare {
	case "on":
		return true
	case "until":
		if f := e.shared[h]; f != nil {
			return float64(p.Uploaded) < p.Times*float64(f.Size)
		}
	}
	return false
}

// SetSharePref changes the priority and PowerShare of shared files. An
// empty priority or mode leaves that one as it is.
func (e *Engine) SetSharePref(hashes []ed2k.Hash, priority, powerShare string, times float64) error {
	if !validPrio(priority) {
		return errors.New("unknown priority")
	}
	switch powerShare {
	case "", "off", "on":
	case "until":
		if times < 0.1 || times > 1000 {
			return errors.New("PowerShare needs a number of times between 0.1 and 1000")
		}
	default:
		return errors.New("unknown PowerShare mode")
	}
	e.mu.Lock()
	for _, h := range hashes {
		if e.shared[h] == nil {
			continue
		}
		p := e.sharePrefLocked(h)
		if priority == "normal" {
			p.Priority = ""
		} else if priority != "" {
			p.Priority = priority
		}
		switch powerShare {
		case "off":
			p.PowerShare, p.Times = "", 0
		case "on":
			p.PowerShare, p.Times = "on", 0
		case "until":
			p.PowerShare, p.Times = "until", times
		}
	}
	e.prefsDirty = true
	e.mu.Unlock()
	e.saveSharePrefs()
	e.fillSlots()
	return nil
}
