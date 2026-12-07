# splicewire/go-connector

The Go API client for Splicewire. The module is `github.com/splicewire/go-connector`.

The module has two halves:

- `runtime/` is written by hand: the client, the request, the response, the error and a recording
  transport.
- `api/` is generated from the platform's OpenAPI spec, by the same build that generates
  `splicewire/laravel-connector`. It holds one service per domain, with its inputs, types, enums
  and refusals.

The generated half is not in this repository yet. Until it lands, a caller builds each request by
hand, as below. The root package, `splicewire`, holds the client's options and nothing else; its
`New`, which returns the generated client, arrives with the generated half.

Both halves follow one set of rules, the client contract in `splicewire/laravel-beam`:
`docs/go-and-rust-client-contract.md`. The Rust client, `splicewire/rust-connector`, follows the
same contract.

## Use

```go
import (
	"context"
	"fmt"

	"github.com/splicewire/go-connector/runtime"
)

type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func tags(ctx context.Context, token string) error {
	client, err := runtime.New("https://api.example.test", runtime.WithToken(token))
	if err != nil {
		return err
	}

	request := runtime.NewRequest(runtime.MethodGet, "/beam/taxonomy/tags")
	runtime.Query(request, "page", 2)

	response, err := client.Do(ctx, request)
	if err != nil {
		return err
	}
	tags, err := runtime.DataList[Tag](response)
	if err != nil {
		return err
	}
	for _, tag := range tags {
		fmt.Println(tag.ID, tag.Name)
	}
	return nil
}
```

A guest client talks to one tenant's host with a guest token and never sends a bearer token:

```go
client, err := runtime.NewGuest("https://acme.example.test", guestToken)
```

Every failure is one type, `*runtime.Error`, of five kinds. A refusal the request declares arrives
decoded:

```go
request := runtime.NewRequest(runtime.MethodPost, "/beam/taxonomy/tags")
request.Member("name", "First")
request.Refusal(runtime.RefusalOf[Conflict](409, "code"))

_, err := client.Do(ctx, request)

var failure *runtime.Error
var conflict *Conflict
switch {
case errors.As(err, &conflict):
	fmt.Println("refused:", conflict.Code)
case errors.As(err, &failure):
	fmt.Println(failure.Kind, failure.Status(), failure.Response.Text())
}
```

`errors.As` reaches a refusal whose type is an error itself, as every generated one is.
`runtime.AsRefusal[Conflict](err)` reaches one that is not.

## What a caller can rely on

- **One token.** A bearer client sends `Authorization: Bearer <token>`. A guest client sends
  `X-Guest-Token: <token>`. No client sends both, and a blank token is refused when the client is
  built. A client with no token is built by leaving `WithToken` out.
- **Errors.** `Do` returns a `*runtime.Error` for every response outside 200 to 299. Its `Kind` is
  `KindAPI`, which holds the response, or `KindRefusal`, which holds the response and the decoded
  body of a refusal the request declares. `KindTransport` holds the cause when the request did not
  complete, so `errors.Is(err, context.DeadlineExceeded)` works. `KindDecode` holds the response
  when its body could not be read as the type a method returns. `KindConfiguration` says what is
  wrong with a client or an argument before anything is sent. An error's text never holds a token
  or a response body.
- **Timeouts.** A request may take 180 seconds, with 10 seconds to connect. Change the first with
  `runtime.WithTimeout(d)`; a limit of nothing is refused. Every call takes a `context.Context`,
  and cancelling it ends the request. The client puts its limit on each request through that
  context, so a request that outlives the limit and one whose context ran out of time fail the
  same way, on every Go version.
- **Your own HTTP client.** `runtime.WithHTTPClient(doer)` sends through anything with
  `Do(*http.Request) (*http.Response, error)`, which `*http.Client` has. It keeps its own limits
  and gets none from this module; with `WithTimeout` as well, that limit is put on each request.
- **No redirect is followed** by the client this module builds. A 3xx comes back as an API error
  with its `Location` header readable. Following one would send a guest token on to whatever host
  the redirect names, and would send a `POST` again as a `GET`. A client you pass with
  `WithHTTPClient` keeps its own behaviour.
- **TLS** is verified by the client this module builds, and no setting turns that off.
- **The token is not printed.** A `*runtime.Client` formatted with any `fmt` verb shows its base
  URL and the kind of token it has, never the token.
- **One client for many goroutines.** A client is safe for concurrent use. A request is built by
  one goroutine; once built, it can be sent any number of times.

## Test your own code without a network

`runtime.Recorder` is an HTTP client that keeps every request and answers from a queue. With
nothing queued it answers `200` and `{}`.

```go
recorder := runtime.NewRecorder()
recorder.Answer(runtime.JSONResponse(200, map[string]any{"data": []any{}}))

client, err := runtime.New(
	"https://api.example.test",
	runtime.WithToken("test-token"),
	runtime.WithHTTPClient(recorder),
)
// …call the code under test with client…

sent, _ := recorder.Last()
// sent.Method(), sent.URL(), sent.Header("Authorization"), sent.Body
```

`runtime/example_test.go` holds the examples of this file as programs that send through a
`Recorder`, and `go test` runs them.

## Prove a change

All four must pass:

```bash
export GOTOOLCHAIN=local
go build ./...
go vet ./...
test -z "$(gofmt -l .)"
go test ./...
```

`GOTOOLCHAIN=local` makes Go use the toolchain that is installed and never download another.
`gofmt -l .` lists the files it would change and exits 0 either way, so the check is that it
prints nothing. `go test -race ./...` passes too, and is worth a run after a change to the client
or the recorder.

The tests use no network. Most send through a `Recorder`. The ones in `runtime/loopback_test.go`
send the default client's bytes to a listener on `127.0.0.1` and read them back.

## Requirements

Go 1.22 or later, the version `go.mod` names. The module is built and tested on Go 1.22 and on
the current Go. It uses the standard library and nothing else.
