package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	// Version is the version of this client. A release is tagged with the same number.
	Version = "0.1.0"
	// UserAgent is the User-Agent header of every request a client builds: the client's name and
	// its version. Without it a request sent through net/http would carry net/http's own name.
	UserAgent = "splicewire-go-connector/" + Version
)

const (
	// DefaultTimeout is how long a whole request may take through the HTTP client the runtime
	// builds. It is the PHP client's limit.
	DefaultTimeout = 180 * time.Second
	// DefaultConnectTimeout is how long connecting may take. It is the PHP client's limit.
	DefaultConnectTimeout = 10 * time.Second
)

// Doer is the seam a client sends through: an [*http.Client] is one, and so is a [Recorder]. It
// does not judge the status. An error means the request did not complete.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Option sets up a client.
type Option func(*settings)

type settings struct {
	token   *string
	doer    Doer
	timeout *time.Duration
}

// WithToken makes a bearer client: every request carries Authorization: Bearer and the token. A
// blank token is refused. Leave the option out for a client with no token.
func WithToken(token string) Option {
	return func(s *settings) { s.token = &token }
}

// WithHTTPClient sends through the caller's HTTP client in place of the one the runtime builds.
// It keeps its own timeouts, redirects and TLS settings.
func WithHTTPClient(doer Doer) Option {
	return func(s *settings) { s.doer = doer }
}

// WithTimeout limits how long a whole request may take, in place of [DefaultTimeout]. The limit
// is put on each request through its context, so a request that outlives it ends as one whose
// context ran out of time does. With [WithHTTPClient] the caller's client keeps whatever limits
// it has besides.
func WithTimeout(limit time.Duration) Option {
	return func(s *settings) { s.timeout = &limit }
}

type authKind int

const (
	authNone authKind = iota
	authBearer
	authGuest
)

// Client sends requests to one base URL with one token or none. It is safe for use by any number
// of goroutines at once.
//
// The token is held inside the function that writes its header and nowhere else, because a
// function prints as an address under every formatting verb. A field would not do, even behind a
// pointer: a verb that does not fit, such as %s on the struct, prints what the pointer leads to.
type Client struct {
	baseURL    string
	auth       authKind
	authorize  func(http.Header)
	doer       Doer
	perRequest time.Duration
}

// New is a client for the API at a base URL. With [WithToken] it is a bearer client. Without it
// the client sends no token, which is what signing in needs.
func New(baseURL string, opts ...Option) (*Client, error) {
	chosen := apply(opts)
	if chosen.token == nil {
		return build(baseURL, authNone, func(http.Header) {}, chosen)
	}
	token := *chosen.token
	if err := usable("bearer token", token, "leave it out for a client with no token"); err != nil {
		return nil, err
	}
	return build(baseURL, authBearer, func(headers http.Header) {
		headers.Set("Authorization", "Bearer "+token)
	}, chosen)
}

// NewGuest is a guest client: every request carries X-Guest-Token and never a bearer token. The
// base URL is the tenant's own host.
func NewGuest(tenantBaseURL, guestToken string, opts ...Option) (*Client, error) {
	chosen := apply(opts)
	if chosen.token != nil {
		return nil, configError("a guest client never carries a bearer token")
	}
	if err := usable("guest token", guestToken, "a guest client always sends one"); err != nil {
		return nil, err
	}
	return build(tenantBaseURL, authGuest, func(headers http.Header) {
		headers.Set("X-Guest-Token", guestToken)
	}, chosen)
}

func apply(opts []Option) *settings {
	chosen := &settings{}
	for _, opt := range opts {
		if opt != nil {
			opt(chosen)
		}
	}
	return chosen
}

func build(given string, auth authKind, authorize func(http.Header), chosen *settings) (*Client, error) {
	base, err := checkedBaseURL(given)
	if err != nil {
		return nil, err
	}
	if chosen.timeout != nil && *chosen.timeout <= 0 {
		return nil, configError("the timeout has to be longer than nothing")
	}
	client := &Client{baseURL: base, auth: auth, authorize: authorize, doer: chosen.doer}
	if chosen.timeout != nil {
		client.perRequest = *chosen.timeout
	}
	if chosen.doer == nil {
		client.doer = defaultHTTPClient()
		if chosen.timeout == nil {
			client.perRequest = DefaultTimeout
		}
	}
	return client, nil
}

// defaultHTTPClient is the HTTP client the runtime builds. It verifies TLS, and nothing here
// turns that off. It does not follow a redirect: the response is returned as it is, so a token is
// never sent on to the host a redirect names and a POST is never sent again as a GET.
//
// Its transport is the runtime's own, with every setting written here. It is not
// http.DefaultTransport and not a copy of it, so whatever a program did to that one (put another
// RoundTripper in its place, or told it to skip verifying TLS) does not reach this client. The
// settings are the ones net/http documents for its default, with the PHP client's limit on
// connecting, and no TLS configuration, so the certificate and the host name are checked against
// the system's roots.
//
// It has no time limit of its own. The client puts its limit on each request through the
// request's context, which reads the same on every Go version: a request that outlives it fails
// with context.DeadlineExceeded as its cause.
func defaultHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: DefaultConnectTimeout, KeepAlive: 30 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// usable checks a token: one that is blank is refused, and so is one holding a control character,
// which would end the header it is sent in.
func usable(kind, token, instead string) error {
	if strings.TrimSpace(token) == "" {
		return configError("the %s is empty: %s", kind, instead)
	}
	if strings.ContainsFunc(token, unicode.IsControl) {
		return configError("the %s holds a control character", kind)
	}
	return nil
}

// checkedBaseURL is the base URL as it is used: surrounding space and trailing slashes removed.
// No error here repeats the URL or a part of it, which may hold what the caller should not have
// put in it. The parser's own error is not passed on for that reason: it quotes what it could not
// read, a port for one.
func checkedBaseURL(given string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(given), "/")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", configError("the base URL is not a URL")
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return "", configError("the base URL is not an http or https URL")
	}
	if parsed.User != nil {
		return "", configError("the base URL cannot carry a user name or a password: the client sends a token")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(trimmed, "#") {
		return "", configError("the base URL cannot carry a query string or a fragment")
	}
	return trimmed, nil
}

// BaseURL is the base URL every request starts with, without a trailing slash.
func (c *Client) BaseURL() string {
	return c.baseURL
}

// String describes the client. It never holds the token.
func (c *Client) String() string {
	switch c.auth {
	case authBearer:
		return "splicewire client for " + c.baseURL + " (bearer token)"
	case authGuest:
		return "splicewire client for " + c.baseURL + " (guest token)"
	default:
		return "splicewire client for " + c.baseURL + " (no token)"
	}
}

// Do sends a request and returns its response when the status is inside 200 to 299.
//
// It sends the request once. Whatever comes of that is what it returns: it does not send again
// after an error, a time limit or any status. A caller that wants another attempt calls again.
//
// Every other outcome is an [*Error]: a configuration error before anything is sent, a transport
// error when the request did not complete (a context that is cancelled or runs out of time
// included), and for any other status a refusal the request declares or an API error.
func (c *Client) Do(ctx context.Context, request *Request) (*Response, error) {
	if request == nil {
		return nil, configError("there is no request to send")
	}
	if err := request.Err(); err != nil {
		return nil, err
	}
	if ctx == nil {
		return nil, configError("the context is nil: pass context.Background() for none")
	}
	if c.perRequest > 0 {
		limited, cancel := context.WithTimeout(ctx, c.perRequest)
		defer cancel()
		ctx = limited
	}

	contentType := request.ContentType()
	var body io.Reader
	if contentType != "" {
		body = bytes.NewReader(request.Body())
	}
	outgoing, err := http.NewRequestWithContext(ctx, string(request.Method()), c.baseURL+request.target(), body)
	if err != nil {
		// net/http's error quotes the whole URL, the caller's query values included, so it is not
		// passed on. The method and the context were checked above, which leaves the URL.
		return nil, configError("the request could not be built: its path does not make a URL")
	}
	outgoing.Header.Set("Accept", "application/json")
	outgoing.Header.Set("User-Agent", UserAgent)
	c.authorize(outgoing.Header)
	if contentType != "" {
		outgoing.Header.Set("Content-Type", contentType)
	}

	answer, err := c.doer.Do(outgoing)
	if err != nil {
		return nil, &Error{Kind: KindTransport, Cause: err}
	}
	if answer == nil {
		return nil, &Error{Kind: KindTransport, Cause: errors.New("the HTTP client returned no response and no error")}
	}
	var received []byte
	if answer.Body != nil {
		defer answer.Body.Close()
		received, err = io.ReadAll(answer.Body)
		if err != nil {
			return nil, &Error{Kind: KindTransport, Cause: err}
		}
	}
	headers := answer.Header.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	response := &Response{Status: answer.StatusCode, Headers: headers, Body: received}
	if response.IsSuccess() {
		return response, nil
	}
	return nil, failure(request.refusals, response)
}
