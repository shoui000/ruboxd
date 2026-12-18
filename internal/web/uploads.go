package web

import "sync"

// Photo uploads read at the same time, per user and in all. Each one holds
// up to about twice maxUploadBody before decoding (the multipart buffer
// grows by doubling, and photos.Process copies the file), so 8 stay under
// about 256 MB; decoding has its own bound (photoSlots). One more upload is
// refused at once, without a queue, so nobody waits with the read deadline
// running, and one user's slow uploads cannot take every slot.
const (
	uploadsPerUser = 2
	uploadsInAll   = 8
)

// Answers to an upload over the limits.
const (
	msgUploadBusy = "Espere as fotos que você já está enviando terminarem e tente de novo."
	msgServerBusy = "Muitas fotos sendo enviadas agora. Tente de novo em instantes."
)

// uploadCounter counts the uploads being read, per user and in all.
type uploadCounter struct {
	mu     sync.Mutex
	active map[int64]int
	total  int
}

func newUploadCounter() *uploadCounter {
	return &uploadCounter{active: make(map[int64]int)}
}

// acquire reports whether user may start one more upload, and if not, the
// message that says why. When it may, the caller must release it.
func (c *uploadCounter) acquire(user int64) (ok bool, refusal string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.active[user] >= uploadsPerUser:
		return false, msgUploadBusy
	case c.total >= uploadsInAll:
		return false, msgServerBusy
	}
	c.active[user]++
	c.total++
	return true, ""
}

// release ends an upload started by acquire.
func (c *uploadCounter) release(user int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total--
	if c.active[user] <= 1 {
		delete(c.active, user)
		return
	}
	c.active[user]--
}
