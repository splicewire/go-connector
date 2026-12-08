// Package splicewirelaravel installs the Splicewire API client in a Laravel Go application.
//
// List the package in the application's laravel.Options, and read the client from the request or
// from any other context that carries the application:
//
//	Packages: []laravel.Package{splicewirelaravel.New()},
//
//	tags, err := splicewirelaravel.From(r).Tags.ListTag(r, api.TagsListTagInput{})
//
// The client sends through the application's HTTP client ([Transport]), so a test answers its
// requests with httpclienttest and nothing reaches the network. A client on its own HTTP client
// is one that fake does not see.
//
// The package is a module of its own, so that the client's module needs nothing but the standard
// library. It is written against go.laravel.com v0.2.0, the version its go.mod names. Laravel Go
// is a beta that says its API may change before 1.0, so a later version is proved by running
// this module's tests against it.
package splicewirelaravel

import (
	"context"
	"errors"
	"fmt"
	"time"

	laravel "go.laravel.com"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

// Config is the package's settings: the base URL, how long a request may take, and the bearer
// token, which [Config.SetToken] sets.
//
// The token is held inside a function and nowhere else, as the client holds its own, because a
// value with a token in a field prints the token: with %#v, as a field of another value, and in
// a log line or a JSON document that takes the settings whole. Printing the settings shows
// whether a token is set and never the token.
type Config struct {
	// BaseURL is the base URL of the API. SPLICEWIRE_BASE_URL sets it, and the application
	// refuses to start without one.
	BaseURL string
	// Timeout is how long a whole request may take. SPLICEWIRE_HTTP_TIMEOUT sets it, in
	// seconds, and it is 180 seconds unless set.
	Timeout time.Duration

	token func() string
}

// SetToken sets the bearer token, in place of the one SPLICEWIRE_TOKEN set. An empty token
// means none: the client sends no token, which is what signing in needs.
func (c *Config) SetToken(token string) {
	if token == "" {
		c.token = nil

		return
	}
	c.token = func() string { return token }
}

// HasToken reports whether a bearer token is set.
func (c Config) HasToken() bool {
	return c.token != nil
}

// String describes the settings. It never holds the token.
func (c Config) String() string {
	kind := "no token"
	if c.HasToken() {
		kind = "bearer token"
	}

	return "splicewire settings for " + c.BaseURL + " (" + kind + ", " + c.Timeout.String() + " a request)"
}

// Package is the Splicewire client as a Laravel package. Install it with laravel.Options.Packages.
type Package struct {
	configure []func(cfg *Config)
	client    *api.Client
}

// New returns the package. Each configure function changes the settings that the package read
// from the environment.
func New(configure ...func(cfg *Config)) *Package {
	return &Package{configure: configure}
}

// Register reads the settings, builds the client and registers the package as the service that
// [From] reads it back from.
func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	seconds := env.Int("SPLICEWIRE_HTTP_TIMEOUT", int(runtime.DefaultTimeout/time.Second))
	cfg := Config{
		BaseURL: env.String("SPLICEWIRE_BASE_URL", ""),
		Timeout: time.Duration(seconds) * time.Second,
	}
	cfg.SetToken(env.String("SPLICEWIRE_TOKEN", ""))
	for _, change := range p.configure {
		change(&cfg)
	}

	if cfg.BaseURL == "" {
		return errors.New("splicewirelaravel: SPLICEWIRE_BASE_URL is not set")
	}
	if cfg.Timeout <= 0 {
		return errors.New("splicewirelaravel: SPLICEWIRE_HTTP_TIMEOUT must be longer than nothing")
	}

	options := []splicewire.Option{splicewire.WithHTTPClient(Transport{Timeout: cfg.Timeout})}
	if cfg.HasToken() {
		options = append(options, splicewire.WithToken(cfg.token()))
	}

	client, err := splicewire.New(cfg.BaseURL, options...)
	if err != nil {
		return fmt.Errorf("splicewirelaravel: %w", err)
	}
	p.client = client

	app.Services(p)

	return nil
}

// From returns the client of the application that ctx carries. It panics if the application did
// not list the package, because that mistake is in the application's setup.
func From(ctx context.Context) *api.Client {
	return laravel.ServicesOf[*Package](ctx).client
}
