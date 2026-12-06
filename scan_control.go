package main

import (
	"database/sql"
	"errors"
	"net/http"
)

func (a *App) scanControlAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "PUT" {
		fail(w, 405, "GET or PUT required")
		return
	}
	var b struct{ Paused *bool }
	if r.Method == "PUT" && (!body(w, r, &b) || b.Paused == nil) {
		return
	}
	a.scanControlMu.Lock()
	defer a.scanControlMu.Unlock()
	paused := a.scanResume != nil
	if b.Paused != nil && *b.Paused != paused {
		var err error
		if *b.Paused {
			_, err = a.db.Exec("INSERT INTO settings(k,v) VALUES('scan-paused','true') ON CONFLICT(k) DO UPDATE SET v=excluded.v")
			if err == nil {
				a.scanResume = make(chan struct{})
			}
		} else {
			_, err = a.db.Exec("DELETE FROM settings WHERE k='scan-paused'")
			if err == nil {
				close(a.scanResume)
				a.scanResume = nil
			}
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "保存扫描暂停状态失败")
			return
		}
		paused = *b.Paused
	}
	respond(w, M{"Paused": paused})
}
func (a *App) waitScan(job string) {
	a.scanControlMu.Lock()
	ch := a.scanResume
	a.scanControlMu.Unlock()
	if ch == nil {
		return
	}
	previous := "running"
	a.changeActivity(job, func(v *activityEntry) { previous = v.State; v.State = "paused" })
	<-ch
	a.changeActivity(job, func(v *activityEntry) { v.State = previous })
}

// Called during startup before any scan or HTTP work is admitted.
func (a *App) loadScanPause() error {
	var value string
	err := a.db.QueryRow("SELECT v FROM settings WHERE k='scan-paused'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && value == "true" {
		a.scanResume = make(chan struct{})
	}
	return err
}
