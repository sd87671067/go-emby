package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEmbyItemHierarchy(t *testing.T) {
	a, uid, _ := catalogFixture(t)
	for _, prefix := range []string{"", "/emby"} {
		children := prefix + "/Items/s/Children?ParentId=l&SortBy=IndexNumber"
		got := decodeM(t, browseGet(a, children, true))["Items"].([]any)
		if len(got) != 2 || got[0].(map[string]any)["Id"] != "s1" || got[1].(map[string]any)["Id"] != "s2" {
			t.Fatalf("children returned wrong parent or order: %v", got)
		}
		w := browseGet(a, prefix+"/Items/e1/Ancestors?UserId="+uid, true)
		var parents []struct{ ID string }
		if err := json.Unmarshal(w.Body.Bytes(), &parents); w.Code != http.StatusOK || err != nil {
			t.Fatalf("ancestor response: %d %s (%v)", w.Code, w.Body, err)
		}
		var ids []string
		for _, parent := range parents {
			ids = append(ids, parent.ID)
		}
		if !slices.Equal(ids, []string{"s1", "s", "l", "root"}) {
			t.Fatalf("ancestor IDs: %v", ids)
		}
		for _, tc := range []struct {
			path string
			auth bool
			code int
		}{
			{"/Items/e1/Ancestors", false, http.StatusUnauthorized},
			{"/Items/s/Children", false, http.StatusUnauthorized},
			{"/Items/e1/Ancestors?UserId=other", true, http.StatusForbidden},
			{"/Items/missing/Ancestors", true, http.StatusNotFound},
			{"/favicon.ico", false, http.StatusNoContent},
		} {
			if w := browseGet(a, prefix+tc.path, tc.auth); w.Code != tc.code {
				t.Fatalf("%s = %d, want %d", tc.path, w.Code, tc.code)
			}
		}
	}
}

func TestLocalArtworkConditionalCache(t *testing.T) {
	a, _, dir := catalogFixture(t)
	const primary = "/emby/Items/m/Images/Primary"
	request := func(method, path, validator string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if auth {
			r.Header.Set("X-Emby-Token", "browse-test")
		}
		if validator != "" {
			r.Header.Set("If-None-Match", validator)
		}
		w := httptest.NewRecorder()
		a.serve(w, r)
		return w
	}
	original := request(http.MethodGet, primary, "", true)
	etag := original.Header().Get("ETag")
	if original.Code != 200 || original.Header().Get("Cache-Control") != "private, no-cache" || etag == "" {
		t.Fatalf("original: %d %v", original.Code, original.Header())
	}
	tag := strings.Trim(etag, `"`)
	tagged := primary + "/0/" + tag
	conditional := request(http.MethodHead, tagged, `"other", W/`+etag, false)
	if conditional.Code != 304 || !strings.Contains(conditional.Header().Get("Cache-Control"), "immutable") || conditional.Body.Len() != 0 {
		t.Fatalf("tagged conditional HEAD: %d %v", conditional.Code, conditional.Header())
	}
	resized := request(http.MethodGet, tagged+"?MaxWidth=10", etag, false)
	if resized.Code != 200 || resized.Header().Get("ETag") == etag {
		t.Fatalf("thumbnail incorrectly reused original validator: %d %v", resized.Code, resized.Header())
	}
	path := filepath.Join(dir, "poster.png")
	if err := os.WriteFile(path, append(original.Body.Bytes(), 0), 0600); err != nil {
		t.Fatal(err)
	}
	if w := request(http.MethodGet, tagged, etag, false); w.Code != 401 {
		t.Fatalf("stale signed tag bypassed authentication: %d", w.Code)
	}
	if w := request(http.MethodGet, tagged, etag, true); w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-cache" || w.Header().Get("ETag") == etag {
		t.Fatalf("updated artwork reused stale cache: %d %v", w.Code, w.Header())
	}
}

func TestFileRenameUsesExistingAdministratorAndScanGuards(t *testing.T) {
	a, _, _ := catalogFixture(t)
	root := t.TempDir()
	t.Setenv("FILE_MANAGER_ROOT", root)
	const old = "example.txt"
	const next = "renamed.txt"
	if err := os.WriteFile(filepath.Join(root, old), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	request := func(auth bool, filename string) int {
		t.Helper()
		payload, err := json.Marshal(M{"OldPath": "/" + old, "NewPath": "/" + filename})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/files/rename", strings.NewReader(string(payload)))
		if auth {
			r.Header.Set("X-Emby-Token", "browse-test")
		}
		w := httptest.NewRecorder()
		a.serve(w, r)
		return w.Code
	}
	if got := request(false, next); got != http.StatusForbidden {
		t.Fatalf("unauthenticated rename: %d", got)
	}
	if err := os.WriteFile(filepath.Join(root, "existing.txt"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := request(true, "existing.txt"); got != http.StatusBadRequest {
		t.Fatalf("rename onto an existing file: %d", got)
	}
	a.scan.RLock()
	got := request(true, next)
	a.scan.RUnlock()
	if got != http.StatusConflict {
		t.Fatalf("rename during active scan: %d", got)
	}
	if got := request(true, next); got != http.StatusOK {
		t.Fatalf("regular file rename: %d", got)
	}
	data, err := os.ReadFile(filepath.Join(fileRoot(), next))
	if err != nil || string(data) != "original" {
		t.Fatalf("renamed file content = %q, %v", data, err)
	}
}
