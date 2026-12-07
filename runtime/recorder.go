package runtime

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Recorded is one request a [Recorder] was given, as the client built it.
type Recorded struct {
	// Request is the request. Its body has been read: the bytes are in Body.
	Request *http.Request
	// Body is the body bytes. A request with no body has none.
	Body []byte
}

// Method is the HTTP method.
func (r Recorded) Method() string {
	return r.Request.Method
}

// URL is the whole URL as it was sent.
func (r Recorded) URL() string {
	return r.Request.URL.String()
}

// Path is the path as it was sent, with its arguments percent-encoded.
func (r Recorded) Path() string {
	return r.Request.URL.EscapedPath()
}

// Query is the query arguments as decoded names and values, in the order they were sent.
func (r Recorded) Query() []Pair {
	raw := r.Request.URL.RawQuery
	if raw == "" {
		return nil
	}
	var pairs []Pair
	for _, written := range strings.Split(raw, "&") {
		name, value, _ := strings.Cut(written, "=")
		pairs = append(pairs, Pair{Name: unescaped(name), Value: unescaped(value)})
	}
	return pairs
}

// Header is the first value of a header, by a name in any case. A header that was not sent is "".
func (r Recorded) Header(name string) string {
	return r.Request.Header.Get(name)
}

// HasHeader says whether a header was sent, by a name in any case.
func (r Recorded) HasHeader(name string) bool {
	return len(r.Request.Header.Values(name)) > 0
}

func unescaped(written string) string {
	decoded, err := url.QueryUnescape(written)
	if err != nil {
		return written
	}
	return decoded
}

type answer struct {
	response *Response
	cause    error
}

// Recorder is an HTTP client that sends nothing. It keeps every request it is given and answers
// from a list, in order. Once the list is empty it answers 200 with an empty JSON object. A
// request whose context is already done is answered with the context's error.
//
// It is part of the runtime so that a caller's tests need no network either. It is safe for use
// by any number of goroutines at once.
type Recorder struct {
	lock     sync.Mutex
	requests []Recorded
	answers  []answer
}

// NewRecorder is a recorder with nothing queued.
func NewRecorder() *Recorder {
	return &Recorder{}
}

// Answer queues a response.
func (r *Recorder) Answer(response *Response) *Recorder {
	r.lock.Lock()
	defer r.lock.Unlock()
	r.answers = append(r.answers, answer{response: response})
	return r
}

// Fail queues a request that does not complete, with its cause.
func (r *Recorder) Fail(cause error) *Recorder {
	r.lock.Lock()
	defer r.lock.Unlock()
	r.answers = append(r.answers, answer{cause: cause})
	return r
}

// Do keeps the request and gives the next answer.
func (r *Recorder) Do(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		read, err := io.ReadAll(request.Body)
		request.Body.Close()
		if err != nil {
			return nil, err
		}
		body = read
	}

	r.lock.Lock()
	r.requests = append(r.requests, Recorded{Request: request, Body: body})
	next := answer{}
	if len(r.answers) > 0 {
		next = r.answers[0]
		r.answers = r.answers[1:]
	}
	r.lock.Unlock()

	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	if next.cause != nil {
		return nil, next.cause
	}
	response := next.response
	if response == nil {
		response = JSONResponse(http.StatusOK, map[string]any{})
	}
	headers := response.Headers.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	return &http.Response{
		Status:        http.StatusText(response.Status),
		StatusCode:    response.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        headers,
		Body:          io.NopCloser(bytes.NewReader(response.Body)),
		ContentLength: int64(len(response.Body)),
		Request:       request,
	}, nil
}

// Requests is every request so far, in order.
func (r *Recorder) Requests() []Recorded {
	r.lock.Lock()
	defer r.lock.Unlock()
	return append([]Recorded(nil), r.requests...)
}

// Last is the latest request, and whether there has been one.
func (r *Recorder) Last() (Recorded, bool) {
	r.lock.Lock()
	defer r.lock.Unlock()
	if len(r.requests) == 0 {
		return Recorded{}, false
	}
	return r.requests[len(r.requests)-1], true
}
