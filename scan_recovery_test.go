package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRestartResumesOnlyKnownScanScopeAndKeepsPause(t *testing.T) {
	a := testApp(t)
	root := t.TempDir()
	t.Setenv("MEDIA_ROOTS", root)
	folders := []string{filepath.Join(root, "one"), filepath.Join(root, "two")}
	for _, dir := range folders {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "movie.strm"), []byte("https://example.invalid/movie.mp4\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, lib := range []string{"valid", "corrupt", "legacy"} {
		dir := root
		if lib != "valid" {
			dir = filepath.Join(root, lib)
		}
		if _, err := a.db.Exec("INSERT INTO libraries(id,name,path,kind,status) VALUES(?,?,?,'movies','scanning')", lib, lib, dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.startScanCheckpoint("valid", scanCheckpoint{Version: 1, Roots: []string{root}, Scopes: folders[:1], AllowEmpty: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("INSERT INTO settings(k,v) VALUES(?,?)", scanCheckpointPrefix+"corrupt", "[bad json"); err != nil {
		t.Fatal(err)
	}
	control := func(app *App, paused string) {
		t.Helper()
		w := httptest.NewRecorder()
		app.scanControlAPI(w, httptest.NewRequest(http.MethodPut, "/admin/scan-control", strings.NewReader(`{"Paused":`+paused+`}`)))
		if w.Code != http.StatusOK {
			t.Fatalf("scan control failed: %d %s", w.Code, w.Body)
		}
	}
	control(a, "true")
	restarted := &App{db: a.db, attempts: map[string][]time.Time{}}
	restarted.init()
	if restarted.scanResume == nil {
		t.Fatal("paused state did not survive restart")
	}
	if err := restarted.restoreInterruptedScans(); err != nil {
		t.Fatal(err)
	}
	waitStatus := func(want string) {
		t.Helper()
		var status string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if err := a.db.QueryRow("SELECT status FROM libraries WHERE id='valid'").Scan(&status); err != nil {
				t.Fatal(err)
			}
			if status == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("recovered scan status = %q, want %q", status, want)
	}
	t.Cleanup(func() {
		// A failed assertion must not leave a scan blocked behind a pause.
		restarted.scanControlMu.Lock()
		if restarted.scanResume != nil {
			close(restarted.scanResume)
			restarted.scanResume = nil
		}
		restarted.scanControlMu.Unlock()
		restarted.scan.Lock()
		restarted.scan.Unlock()
	})
	waitStatus("scanning")
	var n int
	if err := a.db.QueryRow("SELECT count(*) FROM items WHERE lib='valid'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("paused scan wrote items: %d, %v", n, err)
	}
	control(restarted, "false")
	waitStatus("idle")
	var path string
	if err := a.db.QueryRow("SELECT min(path),count(*) FROM items WHERE lib='valid'").Scan(&path, &n); err != nil || n != 1 || path != filepath.Join(folders[0], "movie.strm") {
		t.Fatalf("recovery indexed %d paths, first = %q, %v", n, path, err)
	}
	if err := a.db.QueryRow("SELECT count(*) FROM settings WHERE k IN (?, 'scan-paused')", scanCheckpointPrefix+"valid").Scan(&n); err != nil || n != 0 {
		t.Fatalf("completed scan left active settings: %d, %v", n, err)
	}
	if err := a.db.QueryRow("SELECT count(*) FROM libraries WHERE id IN ('corrupt','legacy') AND status='interrupted'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("unrecoverable scan status changed: %d, %v", n, err)
	}
}

func TestScanCheckpointRejectsChangedRootsAndOutOfScopePaths(t *testing.T) {
	root := t.TempDir()
	t.Setenv("MEDIA_ROOTS", root)
	task := scanCheckpoint{Version: 1, Roots: []string{root}, Scopes: []string{filepath.Join(root, "removed", "film.strm")}}
	if !task.canResume([]string{root}) {
		t.Fatal("missing path inside a valid library must be recoverable")
	}
	if task.canResume([]string{filepath.Join(root, "new")}) {
		t.Fatal("recovery accepted changed library roots")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "external")); err != nil {
		t.Fatal(err)
	}
	task.Scopes = []string{filepath.Join(root, "external", "missing", "film.strm")}
	if task.canResume([]string{root}) {
		t.Fatal("recovery followed a symlink outside the library")
	}
}
