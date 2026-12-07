package runtime

import "time"

// Limit is how long this client lets a whole request take, for the tests. Nothing is no limit of
// the client's own.
func (c *Client) Limit() time.Duration { return c.perRequest }
