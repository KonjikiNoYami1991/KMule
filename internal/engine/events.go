package engine

import (
	"sync"
	"time"
)

// Event is something worth telling the user when it happens.
type Event struct {
	ID   int64     `json:"id"`
	Kind string    `json:"kind"` // "completed"
	Time time.Time `json:"time"`
	Hash string    `json:"hash,omitempty"`
	Name string    `json:"name,omitempty"`
	Size int64     `json:"size,omitempty"`
}

const keptEvents = 200

// eventLog keeps the latest events. Numbers start from the clock, so they
// keep growing when KMule restarts.
type eventLog struct {
	mu   sync.Mutex
	last int64
	list []Event
}

func (l *eventLog) lastLocked() int64 {
	if l.last == 0 {
		l.last = time.Now().UnixMilli()
	}
	return l.last
}

func (l *eventLog) add(ev Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = l.lastLocked() + 1
	ev.ID, ev.Time = l.last, time.Now()
	l.list = append(l.list, ev)
	if len(l.list) > keptEvents {
		l.list = append([]Event(nil), l.list[len(l.list)-keptEvents:]...)
	}
}

// Events returns the events after number since, and the number of the last
// one. A negative since asks only for that number.
func (e *Engine) Events(since int64) (int64, []Event) {
	l := &e.events
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Event{}
	if since >= 0 {
		for _, ev := range l.list {
			if ev.ID > since {
				out = append(out, ev)
			}
		}
	}
	return l.lastLocked(), out
}
