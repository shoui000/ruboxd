package web

import "testing"

func TestUploadCounter(t *testing.T) {
	c := newUploadCounter()
	type step struct {
		user    int64
		release bool
		wantOK  bool
		wantMsg string
	}
	// Users 1 to 4 take two uploads each: the global cap of 8.
	var steps []step
	for u := int64(1); u <= uploadsInAll/uploadsPerUser; u++ {
		for range uploadsPerUser {
			steps = append(steps, step{user: u, wantOK: true})
		}
	}
	steps = append(steps,
		step{user: 1, wantMsg: msgUploadBusy},  // user 1 is at the per-user limit
		step{user: 9, wantMsg: msgServerBusy},  // user 9 has none, but the server is full
		step{user: 2, release: true},           // one of user 2's ends
		step{user: 9, wantOK: true},            // and frees a slot for user 9
		step{user: 10, wantMsg: msgServerBusy}, // full again
	)
	for i, s := range steps {
		if s.release {
			c.release(s.user)
			continue
		}
		ok, msg := c.acquire(s.user)
		if ok != s.wantOK || msg != s.wantMsg {
			t.Fatalf("step %d: acquire(%d) = %v %q, want %v %q", i, s.user, ok, msg, s.wantOK, s.wantMsg)
		}
	}

	// Releasing everything leaves nothing counted.
	for u := int64(1); u <= uploadsInAll/uploadsPerUser; u++ {
		n := c.active[u]
		for range n {
			c.release(u)
		}
	}
	c.release(9)
	if c.total != 0 || len(c.active) != 0 {
		t.Errorf("after releasing all: total = %d, users = %v", c.total, c.active)
	}
}
