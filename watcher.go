package main

import (
	"context"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

func (a *App) watchDelay() int {
	var s string
	a.db.QueryRow("SELECT v FROM settings WHERE k='watch_delay_seconds'").Scan(&s)
	n, e := strconv.Atoi(s)
	if e != nil || n < 10 || n > 86400 {
		return 30
	}
	return n
}

// One event loop owns the debounce queue; a library has at most one running job.
func (a *App) watchMedia() { a.watchMediaContext(context.Background()) }
func (a *App) watchMediaContext(ctx context.Context) {
	w, e := fsnotify.NewWatcher()
	if e != nil {
		log.Printf("media watcher: %v", e)
		return
	}
	defer w.Close()
	roots := map[string]string{}
	watched := map[string]bool{}
	pending := map[string]time.Time{}
	changes := map[string]map[string]bool{}
	fullRefresh := map[string]bool{}
	retries := map[string]watchRegistrationRetry{}
	running := map[string]bool{}
	done := make(chan string, 32)
	queueFullRefresh := func(lib string, now time.Time) {
		pending[lib] = now
		fullRefresh[lib] = true
		delete(changes, lib)
	}
	addTree := func(tree, root, lib string, now time.Time) {
		retry := retries[root]
		if now.Before(retry.next) {
			return
		}
		err := boundedWalk(tree, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if !watched[p] {
				if err = w.Add(p); err != nil {
					return err
				}
				watched[p] = true
			}
			return nil
		})
		if err != nil {
			if retry.delay == 0 {
				log.Printf("media watcher %s: %v; retrying directory registration", root, err)
			}
			retries[root] = retry.afterFailure(now)
			return
		}
		if tree == root && retry.delay != 0 {
			delete(retries, root)
			queueFullRefresh(lib, now)
		}
	}
	syncRoots := func(now time.Time) {
		next := map[string]string{}
		libs := a.libraries()
		if !a.defaultOn("watch_enabled") {
			libs = nil
			clear(pending)
			clear(changes)
			clear(fullRefresh)
		}
		for _, l := range libs {
			for _, p := range l["Locations"].([]string) {
				next[p] = l["Id"].(string)
				if _, exists := roots[p]; !exists || !watched[p] || retries[p].delay != 0 {
					addTree(p, p, next[p], now)
				}
			}
		}
		for p := range watched {
			keep := false
			for root := range next {
				if p == root || strings.HasPrefix(p, root+"/") {
					keep = true
					break
				}
			}
			if !keep {
				w.Remove(p)
				delete(watched, p)
			}
		}
		for root := range retries {
			if _, exists := next[root]; !exists {
				delete(retries, root)
			}
		}
		roots = next
	}
	syncRoots(time.Now())
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	refresh := time.NewTicker(15 * time.Second)
	defer refresh.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
				continue
			}
			for root, lib := range roots {
				if ev.Name == root || strings.HasPrefix(ev.Name, root+"/") {
					pending[lib] = time.Now()
					target := filepath.Dir(ev.Name)
					if strings.EqualFold(filepath.Ext(ev.Name), ".strm") {
						target = ev.Name
					}
					if watched[ev.Name] {
						target = ev.Name
					} else if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() {
						target = ev.Name
					}
					if !fullRefresh[lib] && (target == root || strings.HasPrefix(target, root+"/")) {
						if changes[lib] == nil {
							changes[lib] = map[string]bool{}
						}
						changes[lib][target] = true
					}
					if ev.Has(fsnotify.Create) {
						if fi, err := os.Stat(ev.Name); err == nil && fi.IsDir() {
							if retries[root].delay == 0 {
								addTree(ev.Name, root, lib, pending[lib])
							}
						}
					}
				}
			}
			if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				for p := range watched {
					if p == ev.Name || strings.HasPrefix(p, ev.Name+"/") {
						w.Remove(p)
						delete(watched, p)
						if lib, ok := roots[p]; ok {
							retries[p] = retries[p].afterFailure(time.Now())
							queueFullRefresh(lib, time.Now())
						}
					}
				}
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Printf("media watcher: %v", err)
			now := time.Now()
			for root, lib := range roots {
				queueFullRefresh(lib, now)
				retries[root] = retries[root].afterFailure(now)
			}
		case lib := <-done:
			delete(running, lib)
		case now := <-refresh.C:
			syncRoots(now)
		case now := <-tick.C:
			if !a.defaultOn("watch_enabled") {
				clear(pending)
				clear(changes)
				clear(fullRefresh)
				continue
			}
			delay := time.Duration(a.watchDelay()) * time.Second
			for lib, changed := range pending {
				if !running[lib] && now.Sub(changed) >= delay {
					delete(pending, lib)
					running[lib] = true
					scopes := []string{}
					for path := range changes[lib] {
						covered := false
						for other := range changes[lib] {
							if other != path && strings.HasPrefix(path, other+"/") {
								covered = true
								break
							}
						}
						if !covered {
							scopes = append(scopes, path)
						}
					}
					delete(changes, lib)
					delete(fullRefresh, lib)
					go func(id string, paths []string) {
						a.scanLibraryScoped(id, false, len(paths) > 0, paths)
						select {
						case done <- id:
						case <-ctx.Done():
						}
					}(lib, scopes)
				}
			}
		}
	}
}

type watchRegistrationRetry struct {
	next  time.Time
	delay time.Duration
}

func (r watchRegistrationRetry) afterFailure(now time.Time) watchRegistrationRetry {
	r.delay = min(max(2*r.delay, 5*time.Second), 5*time.Minute)
	r.next = now.Add(r.delay)
	return r
}
