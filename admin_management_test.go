package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatchDelayAndIdentity(t *testing.T) {
	a := testApp(t)
	if a.watchDelay() != 30 {
		t.Fatal("default")
	}
	w := httptest.NewRecorder()
	a.enhancementSettings(w, httptest.NewRequest("PUT", "/admin/enhancements", strings.NewReader(`{"WatchDelaySeconds":9}`)))
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	a.enhancementSettings(w, httptest.NewRequest("PUT", "/admin/enhancements", strings.NewReader(`{"WatchDelaySeconds":10}`)))
	if w.Code != 200 || a.watchDelay() != 10 {
		t.Fatal(w.Code)
	}
	var uid string
	a.db.QueryRow("SELECT id FROM users LIMIT 1").Scan(&uid)
	w = httptest.NewRecorder()
	a.userIdentity(w, httptest.NewRequest("PUT", "/admin/user-identity", strings.NewReader(`{"ID":"`+uid+`","Name":"renamed","Password":"new-password-123"}`)))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var name string
	a.db.QueryRow("SELECT name FROM users WHERE id=?", uid).Scan(&name)
	if name != "renamed" {
		t.Fatal(name)
	}
}
func TestWatcherDebounce(t *testing.T) {
	a := testApp(t)
	root := t.TempDir()
	a.db.Exec("INSERT INTO libraries(id,name,path,kind) VALUES('watch','watch',?,'movies')", root)
	a.db.Exec("INSERT INTO settings VALUES('watch_delay_seconds','10')")
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { defer close(finished); a.watchMediaContext(ctx) }()
	defer func() { cancel(); <-finished; a.scan.Lock(); a.scan.Unlock() }()
	time.Sleep(time.Second)
	p := filepath.Join(root, "movie.strm")
	os.WriteFile(p, []byte("https://example.com/video"), 0644)
	time.Sleep(2 * time.Second)
	os.WriteFile(p, []byte("https://example.com/video2"), 0644)
	time.Sleep(3 * time.Second)
	var n int
	a.db.QueryRow("SELECT count(*) FROM items WHERE lib='watch'").Scan(&n)
	if n != 0 {
		t.Fatal("scanned before debounce")
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		a.db.QueryRow("SELECT count(*) FROM items WHERE lib='watch'").Scan(&n)
		if n == 1 {
			break
		}
		time.Sleep(time.Second)
	}
	if n != 1 {
		t.Fatal("watcher did not scan")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		a.db.QueryRow("SELECT count(*) FROM items WHERE lib='watch'").Scan(&n)
		if n == 0 {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("watcher did not remove last deleted file")
}

func TestWatcherReconcilesAfterUnavailableRootReturns(t *testing.T) {
	a := testApp(t)
	base := t.TempDir()
	root := filepath.Join(base, "returning")
	t.Setenv("MEDIA_ROOTS", base)
	if _, err := a.db.Exec("INSERT INTO libraries(id,name,path,kind) VALUES('returning','returning',?,'movies')", root); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("INSERT INTO settings VALUES('watch_delay_seconds','10')"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.watchMediaContext(ctx)
	}()
	defer func() {
		cancel()
		<-done
		a.scan.Lock()
		a.scan.Unlock()
	}()

	// Allow the initial registration to fail before restoring the directory
	// with a preexisting media file. The watcher cannot receive its create event.
	time.Sleep(time.Second)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "example.strm")
	if err := os.WriteFile(path, []byte("https://example.invalid/video"), 0600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(35 * time.Second); time.Now().Before(deadline); {
		var status string
		var count int
		if err := a.db.QueryRow("SELECT status,count FROM libraries WHERE id='returning'").Scan(&status, &count); err != nil {
			t.Fatal(err)
		}
		if status == "idle" && count == 1 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("watch registration recovered without indexing files created while it was unavailable")
}
