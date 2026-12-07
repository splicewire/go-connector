// Package splicewire is the API client for Splicewire.
//
// [New] returns the client. Each domain of the API is a service on it, and each method of a
// service sends one request.
//
// The client is in two halves. Package runtime is written by hand: the client, the request
// builder, the response reader, the errors and a recorder for tests. Package api is generated
// from the API's own description: a service for each domain, the inputs, records and enums they
// send and return, and for each request a function that returns it unsent.
//
// The options a client is set up with are named here too, so a caller builds a client with this
// package alone.
package splicewire

import (
	"time"

	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

// Option sets up a client.
type Option = runtime.Option

// New is the client for the API at a base URL. With [WithToken] it is a bearer client. Without
// it the client sends no token, which is what signing in needs.
func New(baseURL string, opts ...Option) (*api.Client, error) {
	client, err := runtime.New(baseURL, opts...)
	if err != nil {
		return nil, err
	}
	return api.NewClient(client), nil
}

// NewGuest is a guest client: every request carries X-Guest-Token and never a bearer token. The
// base URL is the tenant's own host.
func NewGuest(tenantBaseURL, guestToken string, opts ...Option) (*api.Client, error) {
	client, err := runtime.NewGuest(tenantBaseURL, guestToken, opts...)
	if err != nil {
		return nil, err
	}
	return api.NewClient(client), nil
}

// WithToken makes a bearer client. Leave it out for a client with no token.
func WithToken(token string) Option {
	return runtime.WithToken(token)
}

// WithHTTPClient sends through the caller's HTTP client in place of the one the runtime builds.
func WithHTTPClient(doer runtime.Doer) Option {
	return runtime.WithHTTPClient(doer)
}

// WithTimeout limits how long a whole request may take.
func WithTimeout(limit time.Duration) Option {
	return runtime.WithTimeout(limit)
}
