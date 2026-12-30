package engine

import "testing"

func TestSlots(t *testing.T) {
	e := &Engine{upActive: map[*peer]*upSession{}}
	for _, c := range []struct{ fixed, limit, speed, want int }{
		{8, 1000, 0, 8},     // a fixed number is taken as it is
		{0, 5, 0, 2},        // never fewer than two
		{0, 500, 0, 10},     // 500 KB/s at 50 per slot
		{0, 500, 25, 20},    // or at 25 per slot
		{0, 100000, 0, 100}, // never more than a hundred
		{0, 0, 0, 20},       // no limit: twenty to start with
	} {
		e.set.UploadSlots, e.set.UploadLimitKB, e.set.SlotSpeedKB = c.fixed, c.limit, c.speed
		if got := e.slotsLocked(); got != c.want {
			t.Errorf("fixed %d limit %d speed %d: %d slots, want %d", c.fixed, c.limit, c.speed, got, c.want)
		}
	}
	// No limit: the number grows with what is actually uploaded.
	e.set = Settings{}
	e.upSpeed = 3000 * 1024
	if got := e.slotsLocked(); got != 62 {
		t.Errorf("unlimited at 3000 KB/s: %d slots, want 62", got)
	}

	// Limit 200 KB/s gives 4 slots. All busy but slow, with clients
	// waiting: a slot is added every ten seconds, up to twice the number.
	e.set = Settings{UploadLimitKB: 200}
	e.upSpeed = 40 * 1024
	e.upQueue = []*upEntry{{}}
	for i := 0; i < 4; i++ {
		e.upActive[&peer{}] = &upSession{}
	}
	added := 0
	for s := 0; s < 100; s++ {
		if e.slotTickLocked() {
			added++
			e.upActive[&peer{}] = &upSession{} // the new slot is taken at once
		}
	}
	if added != 4 || e.slotsLocked() != 8 {
		t.Fatalf("added %d slots, now %d; want 4 and 8", added, e.slotsLocked())
	}
	// Once the limit is reached, the added slots go away one a minute.
	e.upSpeed = 200 * 1024
	for s := 0; s < 4*fullUseSeconds; s++ {
		e.slotTickLocked()
	}
	if e.slotsLocked() != 4 {
		t.Fatalf("slots after full use: %d, want 4", e.slotsLocked())
	}
}
