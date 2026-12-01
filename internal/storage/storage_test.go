package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var _ Storage = (*Disk)(nil)

const key = "0123456789abcdef0123456789abcdef"

func newDisk(t *testing.T) (*Disk, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "uploads")
	d, err := NewDisk(root)
	if err != nil {
		t.Fatal(err)
	}
	return d, root
}

func read(t *testing.T, d *Disk, k string) string {
	t.Helper()
	rc, err := d.Open(context.Background(), k)
	if err != nil {
		t.Fatalf("Open(%s): %v", k, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDiskRoundTrip(t *testing.T) {
	ctx := context.Background()
	d, root := newDisk(t)
	if err := d.Put(ctx, key, strings.NewReader("jpeg bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := read(t, d, key); got != "jpeg bytes" {
		t.Errorf("Open = %q, want the stored bytes", got)
	}

	// SPEC §6 layout: <root>/ab/cd/<key>.jpg
	want := filepath.Join(root, "01", "23", key+".jpg")
	info, err := os.Stat(want)
	if err != nil {
		t.Fatalf("file not at %s: %v", want, err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Errorf("file mode = %o, want 640", perm)
	}
	assertNoTempFiles(t, root)

	if err := d.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := d.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open after Delete: error = %v, want ErrNotFound", err)
	}
	if err := d.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing key = %v, want nil", err)
	}
}

func TestDiskPutNeverOverwrites(t *testing.T) {
	ctx := context.Background()
	d, root := newDisk(t)
	if err := d.Put(ctx, key, strings.NewReader("first")); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(ctx, key, strings.NewReader("second")); !errors.Is(err, ErrExists) {
		t.Errorf("second Put error = %v, want ErrExists", err)
	}
	if got := read(t, d, key); got != "first" {
		t.Errorf("content = %q after a refused Put, want the first file", got)
	}
	assertNoTempFiles(t, root)
}

type failingReader struct{ n int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, errors.New("connection reset")
	}
	r.n--
	return copy(p, "x"), nil
}

func TestDiskPutFailureLeavesNothing(t *testing.T) {
	d, root := newDisk(t)
	if err := d.Put(context.Background(), key, &failingReader{n: 3}); err == nil {
		t.Fatal("Put succeeded with a failing reader")
	}
	if _, err := d.Open(context.Background(), key); !errors.Is(err, ErrNotFound) {
		t.Errorf("a failed Put left a file: Open error = %v", err)
	}
	assertNoTempFiles(t, root)
}

// cancelAfter cancels the context after the first read.
type cancelAfter struct {
	cancel context.CancelFunc
}

func (r cancelAfter) Read(p []byte) (int, error) {
	r.cancel()
	return copy(p, "x"), nil
}

func TestDiskPutStopsWhenCancelled(t *testing.T) {
	d, root := newDisk(t)
	ctx, cancel := context.WithCancel(context.Background())
	err := d.Put(ctx, key, cancelAfter{cancel})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Put error = %v, want context.Canceled", err)
	}
	assertNoTempFiles(t, root)

	for name, f := range map[string]func() error{
		"Put":    func() error { return d.Put(ctx, key, strings.NewReader("x")) },
		"Open":   func() error { _, err := d.Open(ctx, key); return err },
		"Delete": func() error { return d.Delete(ctx, key) },
	} {
		if err := f(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s with a cancelled context: error = %v, want context.Canceled", name, err)
		}
	}
}

func TestDiskRejectsInvalidKeys(t *testing.T) {
	ctx := context.Background()
	d, root := newDisk(t)
	outside := filepath.Join(filepath.Dir(root), "outside.jpg")
	for _, k := range []string{
		"",
		"../outside",
		"../../../etc/passwd",
		"0123456789ABCDEF0123456789ABCDEF", // uppercase
		"0123456789abcdef",                 // short
		key + "0",                          // long
		"0123456789abcdef/123456789abcdef",
		"0123456789abcdef0123456789abcde.",
	} {
		t.Run(k, func(t *testing.T) {
			if err := d.Put(ctx, k, strings.NewReader("x")); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Put error = %v, want ErrInvalidKey", err)
			}
			if _, err := d.Open(ctx, k); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Open error = %v, want ErrInvalidKey", err)
			}
			if err := d.Delete(ctx, k); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Delete error = %v, want ErrInvalidKey", err)
			}
		})
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("a key wrote outside the storage root")
	}
}

func TestNewKey(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for range 100 {
		k, err := NewKey()
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(k) {
			t.Fatalf("NewKey = %q, want 32 lowercase hex characters", k)
		}
		if seen[k] {
			t.Fatalf("NewKey repeated %q", k)
		}
		seen[k] = true
		if err := checkKey(k); err != nil {
			t.Errorf("checkKey refused a NewKey key: %v", err)
		}
	}
}

func TestNewDiskFailsOnAFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDisk(filepath.Join(f, "uploads")); err == nil {
		t.Error("NewDisk succeeded under a regular file")
	}
}

func assertNoTempFiles(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(de.Name(), ".upload-") {
			t.Errorf("temporary file left behind: %s", p)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestReaderCtxPassesData(t *testing.T) {
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, readerCtx{context.Background(), strings.NewReader("abc")}); err != nil || buf.String() != "abc" {
		t.Errorf("copy = %q, %v", buf.String(), err)
	}
}
