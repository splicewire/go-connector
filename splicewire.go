// Package splicewire is the API client for Splicewire.
//
// The client is in two halves. Package runtime is written by hand: the client, the request
// builder, the response reader, the errors and a recorder for tests. Package api is generated
// from the API's own description, one service for each domain, and is not in this module yet.
//
// The options a client is set up with are named here too, so a caller that only builds a client
// imports one package.
package splicewire

import (
	"time"

	"github.com/splicewire/go-connector/runtime"
)

// Option sets up a client.
type Option = runtime.Option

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
