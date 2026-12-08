// Package laravelgo installs the Splicewire API client in a Laravel Go application.
//
// List the package in the application's laravel.Options, and read the client from the request or
// from any other context that carries the application:
//
//	Packages: []laravel.Package{laravelgo.New()},
//
//	tags, err := laravelgo.From(r).Tags.ListTag(r, api.TagsListTagInput{})
//
// The client sends through the application's HTTP client ([Transport]), so a test answers its
// requests with httpclienttest and nothing reaches the network. A client on its own HTTP client
// is one that fake does not see.
//
// The package is a module of its own, so that the client's module needs nothing but the standard
// library. It is written against go.laravel.com v0.2.0, the version its go.mod names. Laravel Go
// is a beta that says its API may change before 1.0, so a later version is proved by running
// this module's tests against it.
package laravelgo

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

// Config is the package's settings.
type Config struct {
	// BaseURL is the base URL of the API. SPLICEWIRE_BASE_URL sets it, and the application
	// refuses to start without one.
	BaseURL string
	// Token is the bearer token. SPLICEWIRE_TOKEN sets it. Without one the client sends no
	// token, which is what signing in needs.
	Token string
	// Timeout is how long a whole request may take. SPLICEWIRE_HTTP_TIMEOUT sets it, in
	// seconds, and it is 180 seconds unless set.
	Timeout time.Duration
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
		Token:   env.String("SPLICEWIRE_TOKEN", ""),
		Timeout: time.Duration(seconds) * time.Second,
	}
	for _, change := range p.configure {
		change(&cfg)
	}

	if cfg.BaseURL == "" {
		return errors.New("laravelgo: SPLICEWIRE_BASE_URL is not set")
	}
	if cfg.Timeout <= 0 {
		return errors.New("laravelgo: SPLICEWIRE_HTTP_TIMEOUT must be longer than nothing")
	}

	options := []splicewire.Option{splicewire.WithHTTPClient(Transport{Timeout: cfg.Timeout})}
	if cfg.Token != "" {
		options = append(options, splicewire.WithToken(cfg.Token))
	}

	client, err := splicewire.New(cfg.BaseURL, options...)
	if err != nil {
		return fmt.Errorf("laravelgo: %w", err)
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
