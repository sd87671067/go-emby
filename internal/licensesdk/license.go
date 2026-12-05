// Package licensesdk is a no-op in the open-source build.
//
// The source in this repository does not contact any license server, does not
// read a license key and does not read a host machine identifier. Every request
// is served. The package keeps the API that main.go expects so the rest of the
// code does not need to change.
package licensesdk

import (
	"context"
	"net/http"
)

// Client is a placeholder that always reports a valid state.
type Client struct {
	OnError func(string)
}

// NewFromEnv returns a Client that needs no configuration.
func NewFromEnv() (*Client, error) { return &Client{}, nil }

// Refresh does nothing.
func (c *Client) Refresh(ctx context.Context) {}

// Run blocks until ctx is cancelled.
func (c *Client) Run(ctx context.Context) { <-ctx.Done() }

// Status always reports valid.
func (c *Client) Status() (bool, string, string) { return true, "open-source", "" }

// Middleware returns next unchanged.
func (c *Client) Middleware(next http.Handler) http.Handler { return next }
