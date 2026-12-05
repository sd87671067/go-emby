package licensesdk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNoOpMiddlewareServesEveryRequest(t *testing.T) {
	c, err := NewFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	h := c.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, path := range []string{"/Items", "/health", "/emby/Items", "/web/index.html"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 204 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	if ok, _, reason := c.Status(); !ok || reason != "" {
		t.Fatalf("unexpected status: %v %q", ok, reason)
	}
}

func TestRunStopsWithContext(t *testing.T) {
	c, _ := NewFromEnv()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}
