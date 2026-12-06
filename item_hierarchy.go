package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

func (a *App) itemHierarchyRoute(w http.ResponseWriter, r *http.Request, u User, itemID, resource string) bool {
	resource = strings.ToLower(resource)
	if resource != "ancestors" && resource != "children" {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		fail(w, http.StatusMethodNotAllowed, "GET required")
		return true
	}
	if uid := q(r, "UserId"); uid != "" && (u.API || uid != u.ID) {
		fail(w, http.StatusForbidden, "无权限")
		return true
	}
	if resource == "children" {
		setQuery(r, "ParentId", itemID)
		a.items(w, r, u, false)
	} else {
		a.itemAncestors(w, r, u, itemID)
	}
	return true
}

func (a *App) itemAncestors(w http.ResponseWriter, r *http.Request, u User, itemID string) {
	if itemID == "root" || itemID == a.serverID {
		respond(w, []M{})
		return
	}
	x, err := a.item(itemID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "媒体查询失败")
		return
	}
	libraryID := itemID
	var parents []Item
	if err == nil {
		libraryID = x.Lib
		seen := map[string]bool{x.ID: true}
		for x.Parent != "" && x.Parent != libraryID {
			if seen[x.Parent] {
				fail(w, http.StatusInternalServerError, "媒体层级循环")
				return
			}
			seen[x.Parent] = true
			x, err = a.item(x.Parent)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && x.Lib != libraryID) {
				fail(w, http.StatusNotFound, "父级不存在")
				return
			}
			if err != nil {
				fail(w, http.StatusInternalServerError, "父级查询失败")
				return
			}
			parents = append(parents, x)
		}
	}
	for _, library := range a.libraryDTOs() {
		if library["Id"] == libraryID {
			out := a.listDTOs(parents, r, u)
			if itemID != libraryID {
				out = append(out, library)
			}
			respond(w, append(out, a.rootDTO()))
			return
		}
	}
	fail(w, http.StatusNotFound, "媒体不存在")
}
