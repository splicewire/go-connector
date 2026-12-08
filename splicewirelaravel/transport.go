package splicewirelaravel

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/httpclient"

	"github.com/splicewire/go-connector/runtime"
)

// Transport sends a client's requests through the HTTP client of the Laravel application that
// each request's context carries. That is what lets httpclienttest answer them in a test, and
// what puts them in the application's hooks, logs and traces.
//
// It is the client's transport seam, a [runtime.Doer]. [New] installs it for the client that
// [From] returns. A client built by hand takes it the same way:
//
//	client, err := splicewire.NewGuest(tenantURL, guestToken,
//		splicewire.WithHTTPClient(splicewirelaravel.Transport{}))
//
// Every call through it needs a context that carries the application: the request a handler
// received, the context a job, a listener or a command received, or a test client's Context.
// Laravel panics for any other, context.Background among them.
//
// It keeps three rules of the client the runtime builds, where Laravel's client would do
// otherwise: no redirect is followed, a request is sent once whatever retries the application
// gave its HTTP client, and a response with any status comes back as a response. The rest of what
// the application set on its HTTP client applies: its hooks, and any default header whose name
// the request does not carry itself. The request carries the client's own User-Agent
// ([runtime.UserAgent]), so that one is sent in place of Laravel's and of one the application
// set.
type Transport struct {
	// Timeout is how long a whole request may take, in place of Laravel's 30 seconds. Zero or
	// less means [runtime.DefaultTimeout].
	Timeout time.Duration
}

var _ runtime.Doer = Transport{}

// Do sends the request and returns the response as it arrived.
func (t Transport) Do(request *http.Request) (*http.Response, error) {
	limit := t.Timeout
	if limit <= 0 {
		limit = runtime.DefaultTimeout
	}

	// Retry(1) is one attempt. It also makes Laravel return a status outside 200 to 299 as an
	// error, as an application's own Retry or EnsureSuccessful would, which is read back below.
	client := httpclient.CheckRedirect(stopAtRedirect).Retry(1).Timeout(limit)

	for name, values := range request.Header {
		client = client.Header(name, strings.Join(values, ", "))
	}

	if request.Body != nil && request.Body != http.NoBody {
		body, err := io.ReadAll(request.Body)
		if closing := request.Body.Close(); err == nil {
			err = closing
		}
		if err != nil {
			return nil, err
		}
		client = client.Body(body, request.Header.Get("Content-Type"))
	}

	answer, err := client.Send(request.Context(), request.Method, request.URL.String())
	if err != nil {
		var status *httpclient.StatusError
		if !errors.As(err, &status) || status.Response == nil {
			return nil, err
		}
		answer = status.Response
	}

	header := answer.Header.Clone()
	if header == nil {
		header = http.Header{}
	}

	return &http.Response{
		Status:        strconv.Itoa(answer.Status) + " " + http.StatusText(answer.Status),
		StatusCode:    answer.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(answer.Body)),
		ContentLength: int64(len(answer.Body)),
		Request:       request,
	}, nil
}

// stopAtRedirect returns a response with a 3xx status as it is. Following it would send a guest
// token on to whatever host the redirect names, and would send a POST again as a GET.
func stopAtRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}
