package web

import "sync"

// uploadsPerUser is how many photo uploads of the same user are read at the
// same time, each holding up to maxUploadBody in memory. One more is refused
// at once, without a queue, so a user cannot hold the server's memory with
// parallel uploads, nor make the others wait.
const uploadsPerUser = 2

// msgUploadBusy answers an upload over uploadsPerUser.
const msgUploadBusy = "Espere as fotos que você já está enviando terminarem e tente de novo."

// uploadCounter counts the uploads being read, per user.
type uploadCounter struct {
	mu     sync.Mutex
	active map[int64]int
}

func newUploadCounter() *uploadCounter {
	return &uploadCounter{active: make(map[int64]int)}
}

// acquire reports whether user may start one more upload; when it does, the
// caller must release it.
func (c *uploadCounter) acquire(user int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[user] >= uploadsPerUser {
		return false
	}
	c.active[user]++
	return true
}

// release ends an upload started by acquire.
func (c *uploadCounter) release(user int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[user] <= 1 {
		delete(c.active, user)
		return
	}
	c.active[user]--
}
