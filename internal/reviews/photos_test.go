package reviews

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/photos"
	"github.com/shoui000/ruboxd/internal/storage"
)

// flakyStorage is a disk storage whose Put or Delete can be made to fail.
type flakyStorage struct {
	*storage.Disk
	failPut, failDelete bool
	putsLeft            int // > 0: Put fails after this many more
}

func (f *flakyStorage) Put(ctx context.Context, key string, r io.Reader) error {
	if f.putsLeft > 0 {
		f.putsLeft--
		if f.putsLeft == 0 {
			f.failPut = true
		}
	} else if f.failPut {
		return errors.New("disk full")
	}
	return f.Disk.Put(ctx, key, r)
}

func (f *flakyStorage) Delete(ctx context.Context, key string) error {
	if f.failDelete {
		return errors.New("disk gone")
	}
	return f.Disk.Delete(ctx, key)
}

// photoFixture is the reviews fixture with photo storage in a temp dir.
func photoFixture(t *testing.T) (fixture, *flakyStorage, string) {
	t.Helper()
	f := newFixture(t)
	root := t.TempDir()
	disk, err := storage.NewDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	files := &flakyStorage{Disk: disk}
	f.s = NewStore(f.s.db, f.clock, meals.DefaultSchedule(), files)
	return f, files, root
}

var upload = photos.Result{Photo: []byte("photo bytes"), Thumb: []byte("thumb"), Width: 1600, Height: 1200}

// fileCount counts the files under the storage root.
func fileCount(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAddPhoto(t *testing.T) {
	ctx := context.Background()
	f, files, root := photoFixture(t)

	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); !errors.Is(err, ErrNoReview) {
		t.Fatalf("photo before the review: err = %v, want ErrNoReview", err)
	}
	id := leoReview(t, f)
	p, err := f.s.AddPhoto(ctx, 2, 1, upload)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == 0 || p.Key == p.ThumbKey || p.Width != 1600 || p.Height != 1200 {
		t.Errorf("photo = %+v", p)
	}
	for key, want := range map[string]string{p.Key: "photo bytes", p.ThumbKey: "thumb"} {
		rc, err := files.Open(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if string(got) != want {
			t.Errorf("file %s = %q, want %q", key, got, want)
		}
	}
	if n := f.count(`SELECT COUNT(*) FROM review_photos WHERE review_id = ? AND bytes = ?`, id, len(upload.Photo)); n != 1 {
		t.Errorf("rows = %d, want 1 with the photo size", n)
	}

	// The third photo is the last one of the review.
	for range 2 {
		if _, err := f.s.AddPhoto(ctx, 2, 1, upload); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); !errors.Is(err, ErrPhotoLimit) {
		t.Errorf("4th photo: err = %v, want ErrPhotoLimit", err)
	}
	got, err := f.s.Photos(ctx, id)
	if err != nil || len(got) != 3 || got[0] != p {
		t.Errorf("Photos = %+v, %v; want 3, the first one first", got, err)
	}
	if n := fileCount(t, root); n != 6 {
		t.Errorf("%d files, want 6 (a refused photo leaves none)", n)
	}
}

func TestAddPhotoDailyLimit(t *testing.T) {
	ctx := context.Background()
	f, _, _ := photoFixture(t)
	leoReview(t, f)
	// 30 photos already today (00:00 in Brasília is 03:00 UTC), on another
	// of leo_ec's reviews; one from yesterday does not count.
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (50, 2, 2, 3, 6, ?1, ?1)`, noon)
	const other = 50
	midnight := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO review_photos (review_id, storage_key, thumb_key, width, height, bytes, created_at) VALUES (?, 'y', 'yt', 1, 1, 1, ?)`, other, midnight.Add(-time.Second))
	for i := range MaxPhotosPerDay - 1 {
		f.exec(`INSERT INTO review_photos (review_id, storage_key, thumb_key, width, height, bytes, created_at) VALUES (?, ?, ?, 1, 1, 1, ?)`,
			other, "k"+itoa(i), "t"+itoa(i), midnight)
	}
	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); err != nil {
		t.Fatalf("30th photo of the day: %v", err)
	}
	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); !errors.Is(err, ErrDailyLimit) {
		t.Errorf("31st photo of the day: err = %v, want ErrDailyLimit", err)
	}
	// Another user has their own count.
	if _, err := f.s.Save(ctx, 1, 1, Input{VersionID: 2, RatingX2: 8}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.AddPhoto(ctx, 1, 1, upload); err != nil {
		t.Errorf("ana.l's first photo: %v", err)
	}
}

func TestAddPhotoConcurrentLimit(t *testing.T) {
	ctx := context.Background()
	f, _, root := photoFixture(t)
	id := leoReview(t, f)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = f.s.AddPhoto(ctx, 2, 1, upload)
		}()
	}
	wg.Wait()
	if n := f.count(`SELECT COUNT(*) FROM review_photos WHERE review_id = ?`, id); n != MaxPhotosPerReview {
		t.Errorf("%d photos after 6 uploads at once, want %d", n, MaxPhotosPerReview)
	}
	if n := fileCount(t, root); n != 2*MaxPhotosPerReview {
		t.Errorf("%d files, want %d (refused uploads remove theirs)", n, 2*MaxPhotosPerReview)
	}
}

func TestAddPhotoStorageFails(t *testing.T) {
	ctx := context.Background()
	f, files, root := photoFixture(t)
	leoReview(t, f)
	files.failPut = true
	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); err == nil {
		t.Fatal("AddPhoto with a full disk succeeded")
	}
	if n := f.count(`SELECT COUNT(*) FROM review_photos`); n != 0 {
		t.Errorf("%d rows after a failed upload", n)
	}
	if n := fileCount(t, root); n != 0 {
		t.Errorf("%d files after a failed upload", n)
	}

	// The photo is written, the thumbnail fails: the photo file goes too.
	files.failPut, files.putsLeft = false, 1
	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); err == nil {
		t.Fatal("AddPhoto with a failing thumbnail succeeded")
	}
	if n := fileCount(t, root); n != 0 {
		t.Errorf("%d files after the thumbnail failed", n)
	}

	f.s = NewStore(f.s.db, f.clock, meals.DefaultSchedule(), nil)
	if _, err := f.s.AddPhoto(ctx, 2, 1, upload); !errors.Is(err, ErrNoPhotoStorage) {
		t.Errorf("without storage: err = %v, want ErrNoPhotoStorage", err)
	}
}

func TestDeletePhoto(t *testing.T) {
	ctx := context.Background()
	f, files, root := photoFixture(t)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at, banned_at) VALUES (3, 'bia_m', 'x', 'user', ?1, NULL), (4, 'ex.admin', 'x', 'admin', ?1, ?1)`, noon)
	leoReview(t, f)
	p1, err := f.s.AddPhoto(ctx, 2, 1, upload)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := f.s.AddPhoto(ctx, 2, 1, upload)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		actor  dbq.User
		id     int64
		reason string
		want   error
	}{
		{"another user", dbq.User{ID: 3}, p1.ID, "feia", accounts.ErrForbidden},
		{"admin without a reason", ana, p1.ID, " ", ErrReason},
		{"banned admin", dbq.User{ID: 4}, p1.ID, "feia", accounts.ErrForbidden},
		{"missing photo", leo, 999, "", ErrPhotoNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := f.s.DeletePhoto(ctx, tc.actor, tc.id, tc.reason); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if n := fileCount(t, root); n != 4 {
		t.Fatalf("refused deletes removed files: %d left", n)
	}

	// The author deletes without a reason and without an audit entry.
	if err := f.s.DeletePhoto(ctx, leo, p1.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Open(ctx, p1.Key); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("photo file after delete: %v", err)
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log`); n != 0 {
		t.Errorf("the author's delete wrote %d audit entries", n)
	}

	// An admin deletes with a reason; the files fail to go.
	files.failDelete = true
	if err := f.s.DeletePhoto(ctx, ana, p2.ID, "  Foto de outra coisa. "); !errors.Is(err, ErrFilesLeft) {
		t.Errorf("err = %v, want ErrFilesLeft", err)
	}
	if n := f.count(`SELECT COUNT(*) FROM review_photos`); n != 0 {
		t.Errorf("%d photo rows left", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log WHERE actor_id = 1 AND action = 'review.photo_delete' AND target_type = 'photo' AND target_id = ?
		AND json_extract(data, '$.reason') = 'Foto de outra coisa.' AND json_extract(data, '$.author_id') = 2 AND json_extract(data, '$.review_id') IS NOT NULL`, p2.ID); n != 1 {
		t.Errorf("audit entries = %d, want 1", n)
	}
}

func TestDeleteReviewRemovesPhotoFiles(t *testing.T) {
	ctx := context.Background()
	f, _, root := photoFixture(t)
	id := leoReview(t, f)
	for range 2 {
		if _, err := f.s.AddPhoto(ctx, 2, 1, upload); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.Delete(ctx, ana, id, "Spam."); err != nil {
		t.Fatal(err)
	}
	if n := fileCount(t, root); n != 0 {
		t.Errorf("%d files left after deleting the review", n)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }
