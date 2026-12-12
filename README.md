# splicewire/go-connector

The Go API client for Splicewire. The module is `github.com/splicewire/go-connector`.

The module has two halves:

- `runtime/` is written by hand: the client, the request, the response, the error and a recording
  transport.
- `api/` is generated from the platform's OpenAPI spec, by the same build that generates
  `splicewire/laravel-connector`. It holds one service per domain, with its inputs, types, enums
  and refusals.

The root package, `splicewire`, builds the client and names its options. `MANIFEST.json` lists the
generated files and says which version of the contract they were written to.

`conformance/cases/` holds the requests the PHP client, `splicewire/laravel-connector`'s generated
half, puts on the wire: for each method, the arguments of a few calls and the request each one
sent. The test in `conformance/` makes the same calls with this module and compares.

Both halves follow one set of rules, the client contract in `splicewire/laravel-beam`:
`docs/go-and-rust-client-contract.md`. The Rust client, `splicewire/rust-connector`, follows the
same contract.

## Install

```sh
go get github.com/splicewire/go-connector
```

A release is a tag `vX.Y.Z` on this repository, and `runtime.Version` in that commit is the same
`X.Y.Z`. The client sends it in `User-Agent`. Before `1.0.0`, a release that breaks a caller raises
the middle number.

## Use

Each domain of the API is a service on the client. A method takes a context, the path arguments
in order, then one input value when the operation has a body or query arguments:

```go
import (
	"context"
	"fmt"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

func tags(ctx context.Context, token string) error {
	client, err := splicewire.New("https://api.example.test", splicewire.WithToken(token))
	if err != nil {
		return err
	}

	tags, err := client.Tags.ListTag(ctx, api.TagsListTagInput{
		PerPage: runtime.Ptr[int64](50),
		Filter:  map[string]string{"name": "First"},
	})
	if err != nil {
		return err
	}
	for _, tag := range tags {
		fmt.Println(tag.ID, tag.Name)
	}
	return nil
}
```

An optional argument is a pointer, a list or a map, and `runtime.Ptr` makes the pointer. Left
`nil`, a query argument is not sent, or is sent as the default the API documents; a member of a
JSON body is sent as `null`, or as that default. A required list or map left `nil` is sent empty.

Every request also has a function that returns it unsent, so a caller can read a request before
sending it. `Client.Do` sends one and gives back the response as it came. A request the generated
half does not cover is built by hand and sent the same way:

```go
request := api.TagsListTagRequest(api.TagsListTagInput{Page: runtime.Ptr[int64](2)})
fmt.Println(request.Method(), request.Path(), request.Query())

response, err := client.Do(ctx, request)
if err != nil {
	return err
}
fmt.Println(response.Status, response.Text())

request = runtime.NewRequest(runtime.MethodGet, "/beam/taxonomy/tags")
runtime.Query(request, "page", 3)
_, err = client.Do(ctx, request)
```

A guest client talks to one tenant's host with a guest token and never sends a bearer token:

```go
client, err := splicewire.NewGuest("https://acme.example.test", guestToken)
```

Every failure is one type, `*runtime.Error`, of five kinds. A refusal the operation declares
arrives decoded, as the record the API names for it:

```go
_, err := client.Compositions.Augmentation(ctx, id, api.CompositionsAugmentationCompositionInput{})

var failure *runtime.Error
var refused *api.AugmentationErrorData833de8e7
switch {
case errors.As(err, &refused):
	fmt.Println("refused:", refused.Code, refused.Detail)
case errors.As(err, &failure) && failure.Response != nil:
	fmt.Println(failure.Kind, failure.Status(), failure.Response.Text())
case err != nil:
	// No response arrived, so there is none to read. The text is safe to log.
	fmt.Println(err)
}
```

An error holds a response only when one arrived. `Response` is nil for a request that did not
complete and for a client or an argument that was set up wrongly, so check it, or read the `Kind`,
before reading the response.

`errors.As` reaches a generated refusal because each one is an error itself. For a request built
by hand, `request.Refusal(runtime.RefusalOf[T](status, members...))` declares one, and
`runtime.AsRefusal[T](err)` reaches a `T` that is not an error.

`runtime.New` and `runtime.NewGuest` build the hand-written client alone, for a caller that sends
only requests it builds itself.

## What a caller can rely on

- **One token.** A bearer client sends `Authorization: Bearer <token>`. A guest client sends
  `X-Guest-Token: <token>`. No client sends both, and a blank token is refused when the client is
  built. A client with no token is built by leaving `WithToken` out.
- **Errors.** `Do` returns a `*runtime.Error` for every response outside 200 to 299. Its `Kind` is
  `KindAPI`, which holds the response, or `KindRefusal`, which holds the response and the decoded
  body of a refusal the request declares. `KindTransport` is a request that did not complete: it
  holds the cause and no response, and `errors.Is(err, context.DeadlineExceeded)` and `errors.As`
  reach the cause. `KindDecode` holds the response when its body could not be read as the type a
  method returns. `KindConfiguration` says what is wrong with a client or an argument before
  anything is sent, and holds no response.
- **An error's text is safe to log.** This module writes it, whether it is read with `Error()` or
  printed with `%v`, `%+v`, `%s`, `%q` or `%#v`, which prints the kind and the status alone. It
  never holds a token, a response body or a value from one, a base URL that was refused or a part
  of one, or the words of a transport's or a decoder's own error. A request that did not complete
  says `splicewire: the request did not complete`, with `: it timed out`, `: it was cancelled` or
  `: the connection was not made` after it when the module can tell, and nothing else. A body
  that is not the type a method returns says where and names the Go type, as in
  `data[3] does not decode as api.TagData`. What the text leaves out is on the error for the code
  that needs it: the cause through `errors.Is`, `errors.As` and `Unwrap`, the body on `Response`.
  Those are another package's words and the API's, so log them only where a host name or a body
  may be written down.
- **Timeouts.** A request may take 180 seconds, with 10 seconds to connect. Change the first with
  `splicewire.WithTimeout(d)`; a limit of nothing is refused. Every call takes a `context.Context`,
  and cancelling it ends the request. The client puts its limit on each request through that
  context, so a request that outlives the limit and one whose context ran out of time fail the
  same way, on every Go version.
- **Your own HTTP client.** `splicewire.WithHTTPClient(doer)` sends through anything with
  `Do(*http.Request) (*http.Response, error)`, which `*http.Client` has. It keeps its own limits
  and gets none from this module; with `WithTimeout` as well, that limit is put on each request.
- **No redirect is followed** by the client this module builds. A 3xx comes back as an API error
  with its `Location` header readable. Following one would send a guest token on to whatever host
  the redirect names, and would send a `POST` again as a `GET`. A client you pass with
  `WithHTTPClient` keeps its own behaviour.
- **TLS** is verified by the client this module builds, and no setting turns that off. Its
  transport is its own, with every setting written in this module. It is not
  `http.DefaultTransport` and not a copy of it, so a program or a dependency that replaced that
  one, or told it to skip verification, changes nothing here. It takes a proxy from the
  environment, as `net/http` does.
- **The client names itself.** Every request carries `User-Agent: splicewire-go-connector/<version>`,
  which is `runtime.UserAgent`, through your own HTTP client too. Without it a request would carry
  `net/http`'s name, and the API names a sign-in token after the `User-Agent` that asked for it.
- **A call is sent once.** `Do` sends the request one time and returns what happened. It does not
  send again after an error, a time limit or any status, `Retry-After` included, and no setting
  makes it. A write sent twice is two writes; call again when you want another attempt.
  `net/http` under it writes a request again on another connection only when the first could not
  have delivered it, and a `GET` when a reused connection closed without a byte of an answer. It
  never writes again a `POST`, `PUT`, `PATCH` or `DELETE` the server may have received.
- **The token is not printed.** A client formatted with any `fmt` verb never shows its token. A
  `*runtime.Client` shows its base URL and the kind of token it has.
- **One client for many goroutines.** A client is safe for concurrent use. A request is built by
  one goroutine; once built, it can be sent any number of times.

## Test your own code without a network

`runtime.Recorder` is an HTTP client that keeps every request and answers from a queue. With
nothing queued it answers `200` and `{}`.

```go
recorder := runtime.NewRecorder()
recorder.Answer(runtime.JSONResponse(200, map[string]any{"data": []any{}}))

client, err := splicewire.New(
	"https://api.example.test",
	splicewire.WithToken("test-token"),
	splicewire.WithHTTPClient(recorder),
)
// …call the code under test with client…

sent, _ := recorder.Last()
// sent.Method(), sent.URL(), sent.Header("Authorization"), sent.Body
```

`example_test.go` holds the examples of this file as programs that send through a `Recorder`, and
`runtime/example_test.go` holds the same for a client built from the runtime alone. `go test` runs
both.

## In a Laravel Go application

`splicewirelaravel/` is a module of its own, `github.com/splicewire/go-connector/splicewirelaravel`.
It installs the client in a Laravel Go application and sends its requests through the application's
HTTP client, which is what lets the application's tests answer them with Laravel's HTTP fake. A
client on its own HTTP client is one that fake does not see. `splicewirelaravel/README.md` says how
to use it and what it keeps of the rules above.

## Prove a change

All four must pass:

```bash
export GOTOOLCHAIN=local
go build ./...
go vet ./...
unformatted="$(gofmt -l .)" && test -z "$unformatted"
go test ./...
```

`GOTOOLCHAIN=local` makes Go use the toolchain that is installed and never download another.
`gofmt -l .` lists the files it would change and exits 0 either way, so the check is that it
prints nothing; the assignment comes first so that a `gofmt` that fails to run fails the check too.
`go test -race ./...` passes too, and is worth a run after a change to the client
or the recorder.

The tests use no network. Most send through a `Recorder`. The ones in `runtime/loopback_test.go`
send the default client's bytes to a listener on `127.0.0.1` and read them back.

`go test -run TestReplay ./conformance/` runs the wire replay alone: one subtest for each domain
and, under it, one for each case, each failing with what differs from the request the PHP client
sent. Add `-v` to see every case by name. Without `-run` the package also runs the tests of the
replay's own reader and comparison. A number in a body is compared by what it is worth, exactly:
`2`, `2.0` and `2e0` are one number, `9007199254740993` is not `9007199254740992.0`, and no
number is rounded to compare it.

A change to `api/` is a change to its emitter, which has its own proof in
`splicewire/laravel-beam`: `composer polyglot:go-client -- <this directory>` writes the client for
three APIs into copies of this module, runs the four checks on each, on both Go versions, and
replays the corpus of each API that has one.

None of these commands builds or tests `splicewirelaravel/`, because `./...` stops at a directory
with a `go.mod` of its own. After a change there, or to `splicewire.go` or the runtime's client, run
the same four in `splicewirelaravel/` on Go 1.27 or later.

## Prove it against a server

`examples/liveproof` is the one program here that calls a server. It signs in, makes a thread,
reads it three ways, deletes it, makes a composition, and is refused with the one refusal type
the committed API declares:

```bash
SPLICEWIRE_BASE_URL=http://acme.example.localhost:8000 \
SPLICEWIRE_EMAIL=someone@example.test \
SPLICEWIRE_PASSWORD=... \
go run ./examples/liveproof
```

Run it against a fresh install or a worktree host, never a site that holds real data: the
composition it makes stays, because the client has no method that deletes one. The account has to
be an admin of the tenant at that host, and the tenant must have no Arranger bound, which is how a
fresh install starts.

It prints one line for each step and never the token or a response body. It exits 1 at the first
step that does not hold and 2 when a variable is missing; `go run` exits 1 for both, so build the
program to read the status. The top of `examples/liveproof/main.go` says the rest.

No test runs it. `go build ./...` and `go vet ./...` compile it, so it cannot fall behind the
generated methods it calls without a failed build.

## Requirements

Go 1.22 or later, the version `go.mod` names. The module is built and tested on Go 1.22 and on
the current Go. It uses the standard library and nothing else.

`splicewirelaravel/` is the one part with needs of its own: Go 1.27 and `go.laravel.com` v0.2.0.
