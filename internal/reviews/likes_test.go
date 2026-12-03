package reviews

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestToggleLike(t *testing.T) {
	ctx := context.Background()
	f := companionFixture(t) // users 1 ana.l, 2 leo_ec, 3 bia_m
	id := leoReview(t, f)    // already liked by ana.l

	if _, err := f.s.ToggleLike(ctx, 2, id); !errors.Is(err, ErrOwnReview) {
		t.Errorf("own review: err = %v, want ErrOwnReview", err)
	}
	if _, err := f.s.ToggleLike(ctx, 3, 999); !errors.Is(err, ErrReviewNotFound) {
		t.Errorf("missing review: err = %v, want ErrReviewNotFound", err)
	}
	for i, want := range []Like{{Liked: true, Count: 2}, {Liked: false, Count: 1}, {Liked: true, Count: 2}} {
		got, err := f.s.ToggleLike(ctx, 3, id)
		if err != nil || got != want {
			t.Errorf("toggle %d by bia_m = %+v, %v; want %+v", i, got, err, want)
		}
	}
	// ana.l's like from the fixture goes back.
	if got, err := f.s.ToggleLike(ctx, 1, id); err != nil || got != (Like{Liked: false, Count: 1}) {
		t.Errorf("ana.l's toggle = %+v, %v", got, err)
	}
}

func TestToggleLikeConcurrent(t *testing.T) {
	ctx := context.Background()
	f := companionFixture(t)
	id := leoReview(t, f)
	// An even number of taps at once by the same user ends where it began.
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.s.ToggleLike(ctx, 3, id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := f.count(`SELECT COUNT(*) FROM review_likes WHERE review_id = ? AND user_id = 3`, id); n != 0 {
		t.Errorf("bia_m's likes after 6 taps = %d, want 0", n)
	}
}
