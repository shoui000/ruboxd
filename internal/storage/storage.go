// Package storage keeps uploaded photos behind the Storage interface, so the
// disk can later be swapped for S3/R2 (docs/SPEC.md §6).
package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Storage stores files by key. Keys come from NewKey; the original file name
// is never used.
type Storage interface {
	// Put stores r under key. It fails if the key already exists.
	Put(ctx context.Context, key string, r io.Reader) error
	// Open returns the file stored under key, or an error wrapping ErrNotFound.
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete removes key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
}

var (
	// ErrNotFound means no file has the key.
	ErrNotFound = errors.New("file not found")
	// ErrExists means Put was given a key already in use.
	ErrExists = errors.New("file already exists")
	// ErrInvalidKey means the key was not made by NewKey.
	ErrInvalidKey = errors.New("invalid storage key")
)

// keyRe is the only accepted key shape: it cannot hold a path separator or
// "..", so a key from the database or a URL never leaves the storage root.
var keyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// NewKey returns a random key: 128 bits from crypto/rand in hex.
func NewKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("new storage key: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func checkKey(key string) error {
	if !keyRe.MatchString(key) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return nil
}

// Disk stores files under a root directory as <root>/ab/cd/<key>.jpg, where
// ab and cd are the first characters of the key, so no directory grows too
// large.
type Disk struct {
	root string
}

// NewDisk returns a Disk rooted at root, creating the directory if needed.
func NewDisk(root string) (*Disk, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("create storage root: %w", err)
	}
	return &Disk{root: root}, nil
}

func (d *Disk) path(key string) string {
	return filepath.Join(d.root, key[0:2], key[2:4], key+".jpg")
}

// Put writes r to a temporary file in the target directory and links it into
// place, so readers never see a partial file and an existing key is never
// overwritten.
func (d *Disk) Put(ctx context.Context, key string, r io.Reader) (err error) {
	if err := checkKey(key); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	dst := d.path(key)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".upload-*")
	if err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	defer os.Remove(tmp.Name()) // on failure; after the link Put removes it itself

	if _, err := io.Copy(tmp, readerCtx{ctx, r}); err != nil {
		tmp.Close()
		return fmt.Errorf("put %s: write: %w", key, err)
	}
	if err := tmp.Chmod(0o640); err != nil {
		tmp.Close()
		return fmt.Errorf("put %s: %w", key, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("put %s: sync: %w", key, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	if err := os.Link(tmp.Name(), dst); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("put %s: %w", key, ErrExists)
		}
		return fmt.Errorf("put %s: %w", key, err)
	}
	// The caller stores the key in the database once Put returns, so the new
	// name must survive a crash too: drop the temporary name, then sync the
	// key's directory and the two above it (MkdirAll may have created them).
	// On failure the final name is removed too, so a failed Put never leaves
	// a file behind.
	if err := os.Remove(tmp.Name()); err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("put %s: %w", key, err)
	}
	for dir, i := filepath.Dir(dst), 0; i < 3; dir, i = filepath.Dir(dir), i+1 {
		if err := syncDir(dir); err != nil {
			_ = os.Remove(dst)
			return fmt.Errorf("put %s: sync dir: %w", key, err)
		}
	}
	return nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Open opens the file stored under key.
func (d *Disk) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("open %s: %w", key, err)
	}
	f, err := os.Open(d.path(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("open %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", key, err)
	}
	return f, nil
}

// Delete removes the file stored under key.
func (d *Disk) Delete(ctx context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete %s: %w", key, err)
	}
	if err := os.Remove(d.path(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete %s: %w", key, err)
	}
	return nil
}

// readerCtx stops a copy when ctx is cancelled (a client that gave up).
type readerCtx struct {
	ctx context.Context
	r   io.Reader
}

func (r readerCtx) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
