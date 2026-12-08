package runtime

import (
	"net/http"
	"time"
)

// Limit is how long this client lets a whole request take, for the tests. Nothing is no limit of
// the client's own.
func (c *Client) Limit() time.Duration { return c.perRequest }

// Transport is the transport of the HTTP client the runtime built for this client, for the tests.
// A client that sends through a caller's HTTP client has none.
func (c *Client) Transport() *http.Transport {
	built, ok := c.doer.(*http.Client)
	if !ok {
		return nil
	}
	transport, _ := built.Transport.(*http.Transport)
	return transport
}
