package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/config"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/web"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunCommands(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantErr    string
		wantUsage  bool
		envOverlay map[string]string
	}{
		{name: "help prints usage", args: []string{"help"}, wantUsage: true},
		{name: "unknown command fails with usage", args: []string{"deploy"}, wantErr: `unknown command "deploy"`, wantUsage: true},
		{name: "backup needs a file name", args: []string{"backup"}, wantErr: "exactly one file name", wantUsage: true},
		{name: "createadmin needs a username", args: []string{"createadmin"}, wantErr: "exactly one username", wantUsage: true},
		{name: "createadmin rejects an invalid username", args: []string{"createadmin", "a"}, wantErr: "3 to 20"},
		{name: "serve rejects invalid config", args: []string{"serve"}, wantErr: "RUBOXD_INVITE_TTL",
			envOverlay: map[string]string{"RUBOXD_INVITE_TTL": "x"}},
		{name: "scrape-once rejects invalid config", args: []string{"scrape-once"}, wantErr: "RUBOXD_INVITE_TTL",
			envOverlay: map[string]string{"RUBOXD_INVITE_TTL": "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			getenv := func(k string) string { return tt.envOverlay[k] }
			if tt.envOverlay == nil {
				dir := t.TempDir()
				getenv = func(k string) string {
					if k == "RUBOXD_DATA_DIR" {
						return dir
					}
					return ""
				}
			}
			err := run(context.Background(), tt.args, getenv, strings.NewReader(""), &stderr, discardLog())
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("run: unexpected error %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("run: error = %v, want it to contain %q", err, tt.wantErr)
			}
			if got := strings.Contains(stderr.String(), "uso: ruboxd"); got != tt.wantUsage {
				t.Errorf("usage printed = %v, want %v", got, tt.wantUsage)
			}
		})
	}
}

func TestMigrateCreatesDatabase(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	getenv := func(k string) string {
		if k == "RUBOXD_DATA_DIR" {
			return dir
		}
		return ""
	}
	for i := range 2 { // second run must be a no-op
		if err := run(context.Background(), []string{"migrate"}, getenv, strings.NewReader(""), io.Discard, discardLog()); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ruboxd.db")); err != nil {
		t.Errorf("database file not created: %v", err)
	}
}

func TestServeStopsOnCancel(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	dir := t.TempDir()
	getenv := func(k string) string {
		switch k {
		case "RUBOXD_ADDR":
			return addr
		case "RUBOXD_DATA_DIR":
			return dir
		case "RUBOXD_SCRAPE_ENABLED":
			return "false" // tests never reach ru.ufes.br
		}
		return ""
	}
	go func() { done <- run(ctx, nil, getenv, strings.NewReader(""), io.Discard, discardLog()) }()

	url := fmt.Sprintf("http://%s/healthz", addr)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /healthz = %d", resp.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never came up: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after cancel", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("server did not shut down")
	}
}

// blockUntilDone is a background task that runs until its context ends.
func blockUntilDone(started chan<- struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
}

func TestServeFailsWhenPortIsTaken(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		cfg := config.Config{Addr: l.Addr().String()}
		done <- serve(context.Background(), cfg, discardLog(), web.Options{}, blockUntilDone(started))
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "listen on") {
			t.Errorf("serve = %v, want a listen error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve hung with the port taken")
	}
	select {
	case <-started:
		t.Error("the scheduler started although the port was taken")
	default:
	}
}

func TestServeDoesNotWaitForeverForBackground(t *testing.T) {
	old := backgroundStopTimeout
	backgroundStopTimeout = 50 * time.Millisecond
	t.Cleanup(func() { backgroundStopTimeout = old })

	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	started := make(chan struct{})
	bg := func(context.Context) error { close(started); <-stuck; return nil } // ignores ctx

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, config.Config{Addr: "127.0.0.1:0"}, discardLog(), web.Options{}, bg) }()
	<-started
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve waited forever for a stuck background task")
	}
}

func TestSchedulerFollowsScrapeEnabled(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%v", enabled), func(t *testing.T) {
			bg, err := scheduler(ctx, config.Config{ScrapeEnabled: enabled}, conn, discardLog())
			if err != nil {
				t.Fatal(err)
			}
			if (bg != nil) != enabled {
				t.Errorf("scheduler returned a task = %v, want %v", bg != nil, enabled)
			}
		})
	}
}

func TestServeStopsBackgroundOnCancel(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()

	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	stopped := make(chan struct{})
	bg := func(ctx context.Context) error {
		defer close(stopped)
		return blockUntilDone(started)(ctx)
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, config.Config{Addr: addr}, discardLog(), web.Options{}, bg) }()
	<-started
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve = %v after cancel", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not return after cancel")
	}
	select {
	case <-stopped:
	default:
		t.Error("serve returned before the background task stopped")
	}
}

func TestTogether(t *testing.T) {
	if together(discardLog(), nil, nil) != nil {
		t.Error("together of no task is not nil")
	}
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 2)
	wait := func(ctx context.Context) error { started <- struct{}{}; <-ctx.Done(); return ctx.Err() }
	done := make(chan error, 1)
	go func() { done <- together(discardLog(), wait, nil, wait)(ctx) }()
	<-started
	<-started // both run at the same time
	cancel()
	if err := <-done; err != nil {
		t.Errorf("cancelled tasks returned %v, want nil", err)
	}

	// A task that fails is logged at once, while the others keep running:
	// the scraper must not stop silently until the next shutdown.
	var logs syncBuffer
	ctx, cancel = context.WithCancel(context.Background())
	failed := make(chan struct{})
	boom := func(context.Context) error { defer close(failed); return errors.New("boom") }
	go func() { done <- together(slog.New(slog.NewTextHandler(&logs, nil)), boom, wait)(ctx) }()
	<-started
	<-failed
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "boom") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "background task stopped") || !strings.Contains(logs.String(), "boom") {
		t.Errorf("failed task not logged while the other runs; log = %q", logs.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("together = %v, want nil (failures are logged as they happen)", err)
	}
}

func TestCreateAdmin(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "RUBOXD_DATA_DIR" {
			return dir
		}
		return ""
	}
	const password = "senha-bem-longa"
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	createadmin := func(username, stdin string) error {
		return run(context.Background(), []string{"createadmin", username}, getenv, strings.NewReader(stdin), io.Discard, log)
	}

	if err := createadmin("Ana.L", password+"\n"); err != nil {
		t.Fatalf("createadmin: %v", err)
	}
	if err := createadmin("ana.l", "outra-senha-longa\n"); !errors.Is(err, accounts.ErrUsernameTaken) {
		t.Errorf("second createadmin ana.l: error = %v, want ErrUsernameTaken", err)
	}
	if err := createadmin("leo_ec", "curta\n"); !errors.Is(err, auth.ErrPasswordShort) {
		t.Errorf("short password: error = %v, want ErrPasswordShort", err)
	}
	if strings.Contains(logs.String(), password) {
		t.Error("the password was logged")
	}

	conn, err := db.Open(context.Background(), filepath.Join(dir, "ruboxd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	u, err := accounts.NewStore(conn, clock.Real{}, auth.Hasher{}).ByUsername(context.Background(), "ana.l")
	if err != nil {
		t.Fatalf("admin not stored: %v", err)
	}
	if u.Role != accounts.RoleAdmin {
		t.Errorf("role = %q, want admin", u.Role)
	}
	if ok, err := (auth.Hasher{}).Check(u.PasswordHash, password); err != nil || !ok {
		t.Errorf("stored hash does not match the piped password: %v, %v", ok, err)
	}
}

// syncBuffer is a bytes.Buffer safe for a logger in another goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestWebOptionsLimitAttempts(t *testing.T) {
	// Issue #76: the server must never run without the sign-in and sign-up
	// limits of SPEC §7.
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cfg := config.Defaults()
	cfg.DataDir = t.TempDir()
	opts, err := webOptions(cfg, conn, auth.NewSessionStore(conn, clock.Real{}), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		got  web.Limiter
		want auth.Limit
	}{
		"login per IP":       {opts.LoginPerIP, auth.LoginPerIP},
		"login per username": {opts.LoginPerUsername, auth.LoginPerUsername},
		"sign-up per IP":     {opts.SignupPerIP, auth.SignupPerIP},
	} {
		l, ok := tt.got.(*auth.Limiter)
		if !ok || l == nil {
			t.Errorf("%s: limiter = %#v, want an *auth.Limiter", name, tt.got)
			continue
		}
		if l.Max != tt.want.Max || l.Window != tt.want.Window {
			t.Errorf("%s: %d per %v, want %+v", name, l.Max, l.Window, tt.want)
		}
	}
	if opts.Sessions == nil || opts.Accounts == nil {
		t.Error("sessions or accounts missing")
	}
}

func TestBackupCommand(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "RUBOXD_DATA_DIR" {
			return filepath.Join(dir, "data")
		}
		return ""
	}
	out := filepath.Join(dir, "copia.db")
	backupTo := func() error {
		return run(context.Background(), []string{"backup", out}, getenv, strings.NewReader(""), io.Discard, discardLog())
	}
	// No database yet: a wrong RUBOXD_DATA_DIR must not produce an empty copy.
	if err := backupTo(); err == nil || !strings.Contains(err.Error(), "no database") {
		t.Fatalf("backup without a database = %v, want a \"no database\" error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "ruboxd.db")); err == nil {
		t.Fatal("backup created an empty database")
	}
	if err := run(context.Background(), []string{"migrate"}, getenv, strings.NewReader(""), io.Discard, discardLog()); err != nil {
		t.Fatal(err)
	}
	// One migration undone: backup copies the database as it is, without
	// applying it (the copy before an upgrade must be the old database).
	live, err := db.Open(context.Background(), filepath.Join(dir, "data", "ruboxd.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Exec(`DELETE FROM goose_db_version WHERE id = (SELECT MAX(id) FROM goose_db_version)`); err != nil {
		t.Fatal(err)
	}
	var liveRows int
	if err := live.QueryRow(`SELECT COUNT(*) FROM goose_db_version`).Scan(&liveRows); err != nil {
		t.Fatal(err)
	}
	live.Close()
	if err := backupTo(); err != nil {
		t.Fatalf("backup: %v", err)
	}
	conn, err := db.Open(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM goose_db_version`).Scan(&n); err != nil || n != liveRows {
		t.Errorf("the copy has %d migration rows (err=%v), want %d: backup must not migrate", n, err, liveRows)
	}
	if err := backupTo(); !errors.Is(err, os.ErrExist) {
		t.Errorf("second backup to the same file = %v, want os.ErrExist", err)
	}
}

func TestBackupsFollowInterval(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, filepath.Join(dir, "ruboxd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if backups(config.Config{DataDir: dir, BackupEvery: 0, BackupKeep: 7}, conn, discardLog()) != nil {
		t.Error("RUBOXD_BACKUP_INTERVAL=0 still schedules backups")
	}
	task := backups(config.Config{DataDir: dir, BackupEvery: time.Hour, BackupKeep: 7}, conn, discardLog())
	if task == nil {
		t.Fatal("no backup task with an interval set")
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- task(runCtx) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		matches, _ := filepath.Glob(filepath.Join(dir, "backups", "ruboxd-*.db"))
		if len(matches) == 1 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no copy in %s/backups after 5s", dir)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("task = %v, want context.Canceled", err)
	}
}

func TestResetLinkCommand(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"RUBOXD_DATA_DIR": filepath.Join(dir, "data")}
	getenv := func(k string) string { return env[k] }
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	resetlink := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(context.Background(), append([]string{"resetlink"}, args...), getenv, strings.NewReader(""), &out, log)
		return out.String(), err
	}

	if _, err := resetlink(); err == nil || !strings.Contains(err.Error(), "exactly one username") {
		t.Errorf("without a username = %v", err)
	}
	// No database yet: a wrong RUBOXD_DATA_DIR must not create one.
	if _, err := resetlink("ana.l"); err == nil || !strings.Contains(err.Error(), "no database") {
		t.Fatalf("without a database = %v, want a \"no database\" error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "ruboxd.db")); err == nil {
		t.Fatal("resetlink created an empty database")
	}
	if err := run(context.Background(), []string{"createadmin", "ana.l"}, getenv, strings.NewReader("senha-bem-longa\n"), io.Discard, discardLog()); err != nil {
		t.Fatal(err)
	}
	if _, err := resetlink("ninguem"); !errors.Is(err, accounts.ErrUserNotFound) {
		t.Errorf("unknown user = %v, want ErrUserNotFound", err)
	}

	out, err := resetlink("ana.l")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^/redefinir\?token=([A-Za-z0-9_-]{43})$`)
	m := re.FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "Link de troca de senha de ana.l") || !strings.Contains(out, "RUBOXD_BASE_URL não está definido") {
		t.Fatalf("output without base URL:\n%s", out)
	}
	if strings.Contains(logs.String(), m[1]) {
		t.Error("the token went to the log")
	}

	env["RUBOXD_BASE_URL"] = "https://ruboxd.example.org/"
	out, err = resetlink("ana.l")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^https://ruboxd\.example\.org/redefinir\?token=[A-Za-z0-9_-]{43}$`).MatchString(out) || strings.Contains(out, "não está definido") {
		t.Errorf("output with base URL:\n%s", out)
	}
}
