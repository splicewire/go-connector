# splicewire/go-connector: the Laravel Go package

The Splicewire API client inside a [Laravel Go](https://laravel.com/go) application. The module is
`github.com/splicewire/go-connector/splicewirelaravel`.

The client, `splicewire/go-connector`, sends through an HTTP client of its own, and Laravel's HTTP
fake answers only requests sent with Laravel's HTTP client. This package installs the client in
the application and sends its requests through the application's HTTP client, so a test of the
application answers Splicewire's API with `httpclienttest` and reaches no network. The same
requests pass the application's hooks, logs and traces.

It is a module of its own so that the client's module needs nothing but the standard library.

## Install

```sh
go get github.com/splicewire/go-connector/splicewirelaravel
```

A release of this package is a tag `splicewirelaravel/vX.Y.Z`. Its version is its own, not the
client's.

## Use

List the package in the application's options, and read the client from a request or from any
other context that carries the application:

```go
import (
	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/splicewirelaravel"
)

var options = laravel.Options{
	Packages: []laravel.Package{splicewirelaravel.New()},
}

func tags(r *web.Request) *web.Response {
	tags, err := splicewirelaravel.From(r).Tags.ListTag(r, api.TagsListTagInput{})
	if err != nil {
		return web.Fail(err)
	}
	// …
}
```

The package reads three variables from the application's environment. The names are the ones
`splicewire/laravel-connector` reads:

| Variable | What it sets |
|---|---|
| `SPLICEWIRE_BASE_URL` | The base URL of the API. The application refuses to start without one. |
| `SPLICEWIRE_TOKEN` | The bearer token. Without one the client sends no token. |
| `SPLICEWIRE_HTTP_TIMEOUT` | How long a whole request may take, in seconds. 180 unless set. |

`splicewirelaravel.New(func(cfg *splicewirelaravel.Config) { … })` changes what was read:
`cfg.BaseURL` and `cfg.Timeout` are fields, and `cfg.SetToken(token)` sets the token, where an empty
one means none. The settings never print their token, with any `fmt` verb, in a log line or as JSON:
`cfg.HasToken()` says whether one is set. `splicewirelaravel.From` panics when the application did
not list the package.

A client built by hand sends the same way. A guest client, for one:

```go
guest, err := splicewire.NewGuest(tenantURL, guestToken,
	splicewire.WithHTTPClient(splicewirelaravel.Transport{}))
```

## Test your application without a network

```go
app := laraveltest.New(t, options, laraveltest.Env(map[string]string{
	"SPLICEWIRE_BASE_URL": "https://api.example.test",
	"SPLICEWIRE_TOKEN":    "test-token",
}))
fake := httpclienttest.New(app).
	Respond("api.example.test/beam/taxonomy/tags*", httpclienttest.JSON(map[string]any{
		"data": []map[string]any{{"id": "t1", "name": "First"}},
	})).
	PreventStrayRequests()

tags, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{})
// …tags holds the faked tag; fake.Sent() holds the request: Method, URL, Header, Body…
```

A faked status outside 200 to 299 reaches the client as that response, so a refusal the API
declares is still the typed refusal. A faked failed connection, and a request the fake refuses
because nothing answers it, are transport errors with Laravel's error as the cause
(`errors.Is(err, httpclient.ErrNotFaked)` for the second). The text of such an error is the
client's own, `splicewire: the request did not complete`, and repeats none of Laravel's, which
names the URL.

## What the transport keeps

`splicewirelaravel.Transport` keeps three rules of the client where Laravel's HTTP client would do
otherwise:

- **No redirect is followed.** A 3xx comes back as an API error with its `Location` header
  readable.
- **A request is sent once**, whatever retries the application gave its HTTP client.
- **The limit is the client's**, 180 seconds unless `SPLICEWIRE_HTTP_TIMEOUT` or
  `Transport.Timeout` says otherwise, in place of the 30 seconds Laravel gives a request.

The rest of what the application set on its HTTP client applies: its hooks, and any default
header whose name the request does not carry itself. A header the application adds to every
request it sends is therefore sent to Splicewire too.

`User-Agent` is a header the request carries. The client names itself,
`splicewire-go-connector/<version>`, and that is what is sent, in place of `Laravel-Go/<version>`
and of a `User-Agent` the application gave its HTTP client. A `BeforeSending` hook of the
application runs after the headers are set and can still change one.

Every call needs a context that carries the application: the request a handler received, the
context a job, a listener or a command received, or a test client's `Context()`. Laravel panics
for any other, `context.Background()` among them.

## Prove a change

All four must pass, on Go 1.27 or later, from this directory:

```bash
export GOTOOLCHAIN=local
go build ./...
go vet ./...
test -z "$(gofmt -l .)"
go test -race ./...
```

The tests use no network. A request goes to Laravel's fake or to a listener on `127.0.0.1`, and
the host names and tokens in them are made up. The commands of the client's module do not build
or test this one: `./...` stops at a directory with a `go.mod` of its own.

## Requirements

Go 1.27 or later, Laravel Go's floor, and `go.laravel.com` v0.2.0, the version `go.mod` names.
Laravel Go is a beta that says its API may change before 1.0, so a later version is proved by
running the tests here against it.

`go.mod` requires a tagged version of the client, `github.com/splicewire/go-connector`. The tests
here run against that version, not against the directory above.
