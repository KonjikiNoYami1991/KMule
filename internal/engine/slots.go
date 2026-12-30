package engine

import "time"

// How many upload slots are open at once. With a fixed number in the
// settings that is it. Left to KMule (0), the number follows from the
// upload limit and the speed aimed at for each slot, as in aMule: a slot
// is only worth having if it gets a useful speed. Two additions keep the
// upload capacity in use: when the open slots together stay below the
// limit because the clients in them are slow, more slots are opened; and
// one address never holds more than two slots.

const (
	minSlots         = 2
	maxSlots         = 100
	unlimitedSlots   = 20 // the least with no upload limit, where the capacity is unknown
	defaultSlotSpeed = 50 // KB/s aimed at per slot
	defaultSessionMB = 10 // data per turn in a slot, eMule's figure
	sessionMaxTime   = time.Hour
	slotsPerAddress  = 2

	underUseSeconds = 10 // this long below 85% of the limit opens one more slot
	fullUseSeconds  = 60 // this long near the limit closes one of the added slots
)

func (s *Settings) slotSpeed() int64 {
	if s.SlotSpeedKB > 0 {
		return int64(s.SlotSpeedKB) * 1024
	}
	return defaultSlotSpeed * 1024
}

func (s *Settings) sessionBytes() int64 {
	if s.SessionMB > 0 {
		return int64(s.SessionMB) << 20
	}
	return defaultSessionMB << 20
}

// baseSlotsLocked is the number of slots before any are added for slow
// clients.
func (e *Engine) baseSlotsLocked() int {
	if e.set.UploadSlots > 0 {
		return e.set.UploadSlots
	}
	per := e.set.slotSpeed()
	if e.set.UploadLimitKB == 0 {
		return max(unlimitedSlots, min(maxSlots, int(e.upSpeed/per)+2))
	}
	limit := int64(e.set.UploadLimitKB) * 1024
	return max(minSlots, min(maxSlots, int((limit+per/2)/per)))
}

// slotsLocked is the number of upload slots that may be open now.
func (e *Engine) slotsLocked() int {
	if e.set.UploadSlots > 0 {
		return e.set.UploadSlots
	}
	return min(maxSlots, e.baseSlotsLocked()+e.extraSlots)
}

// slotTickLocked runs once a second: it adds a slot when the upload limit
// is not reached with all slots busy, and takes added slots back when it
// is. It returns true when a slot was added.
func (e *Engine) slotTickLocked() bool {
	if e.set.UploadSlots > 0 || e.set.UploadLimitKB == 0 {
		e.extraSlots, e.underUse, e.fullUse = 0, 0, 0
		return false
	}
	limit := int64(e.set.UploadLimitKB) * 1024
	base := e.baseSlotsLocked()
	switch {
	case e.upSpeed < limit*85/100 && len(e.upActive) >= e.slotsLocked() && len(e.upQueue) > 0:
		e.fullUse = 0
		if e.underUse++; e.underUse >= underUseSeconds {
			e.underUse = 0
			if e.extraSlots < base && base+e.extraSlots < maxSlots { // at most twice the usual number
				e.extraSlots++
				return true
			}
		}
	case e.upSpeed >= limit*95/100:
		e.underUse = 0
		if e.fullUse++; e.fullUse >= fullUseSeconds {
			e.fullUse = 0
			if e.extraSlots > 0 {
				e.extraSlots-- // no one is thrown out: the slot is not given again when its turn ends
			}
		}
	default:
		e.underUse = 0
	}
	return false
}

// addressFullLocked says whether an address already holds as many slots
// as one address may.
func (e *Engine) addressFullLocked(ip string) bool {
	n := 0
	for p := range e.upActive {
		if p.ip == ip {
			n++
		}
	}
	return n >= slotsPerAddress
}
