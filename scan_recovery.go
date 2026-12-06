package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const scanCheckpointPrefix = "running-scan:"

// Checkpoints describe work already admitted by the per-library queue. The
// inventory and catalog remain owned by the normal scanner.
type scanCheckpoint struct {
	Version     int
	Incremental bool
	AllowEmpty  bool
	Scopes      []string
	Roots       []string
}

func (task scanCheckpoint) canResume(roots []string) bool {
	if task.Version != 1 || len(roots) == 0 || !slices.Equal(roots, task.Roots) {
		return false
	}
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		if err != nil || !allowedMediaPath(root) || real != root {
			return false
		}
	}
	for _, scope := range task.Scopes {
		if !filepath.IsAbs(scope) || filepath.Clean(scope) != scope || !withinScanScopes(scope, roots) {
			return false
		}
		// A deleted scope is valid. Any existing ancestor must still stay
		// within the configured library, even after a mount or symlink change.
		for path := scope; ; path = filepath.Dir(path) {
			real, err := filepath.EvalSymlinks(path)
			if err == nil {
				if !withinScanScopes(real, roots) {
					return false
				}
				break
			}
			if !os.IsNotExist(err) || slices.Contains(roots, path) {
				return false
			}
		}
	}
	return len(task.Scopes) > 0 || !task.AllowEmpty
}

func (a *App) startScanCheckpoint(lib string, task scanCheckpoint) error {
	raw, err := json.Marshal(task)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE libraries SET status='scanning',error='' WHERE id=?", lib); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO settings(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v", scanCheckpointPrefix+lib, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *App) finishScanCheckpoint(lib, status, message string, duration time.Duration) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE libraries SET status=?,error=?,count=(
		SELECT count(*) FROM items WHERE lib=? AND kind IN ('Movie','Episode')
	),duration=?,scanned=? WHERE id=?`, status, message, lib, duration.Seconds(), time.Now().Unix(), lib); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM settings WHERE k=?", scanCheckpointPrefix+lib); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *App) restoreInterruptedScans() error {
	rows, err := a.db.Query(`SELECT l.id,s.v FROM libraries l
		JOIN settings s ON s.k=? || l.id WHERE l.status='interrupted'`, scanCheckpointPrefix)
	if err != nil {
		return err
	}
	defer rows.Close()

	tasks := map[string]scanCheckpoint{}
	for rows.Next() {
		var lib, raw string
		if err := rows.Scan(&lib, &raw); err != nil {
			return err
		}
		var task scanCheckpoint
		if err := json.Unmarshal([]byte(raw), &task); err != nil {
			// Keep the original record and require an explicit retry.
			a.recordError(nil, "扫描恢复记录无效", fmt.Sprintf("媒体库 %s 需重新扫描", lib))
			continue
		}
		tasks[lib] = task
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for lib, task := range tasks {
		go a.runLibraryScan(lib, task, true)
	}
	return nil
}
