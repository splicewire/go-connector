package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
)

// Kind says which of the five errors an [Error] is.
type Kind int

const (
	// KindConfiguration is a client or a request that was set up wrongly. Nothing was sent.
	KindConfiguration Kind = iota + 1
	// KindTransport is a request that did not complete.
	KindTransport
	// KindAPI is a response outside 200 to 299 that no declared refusal matched.
	KindAPI
	// KindRefusal is a response that is a refusal the request declares.
	KindRefusal
	// KindDecode is a response inside 200 to 299 whose body is not the method's return type.
	KindDecode
)

// String is the kind's name.
func (k Kind) String() string {
	switch k {
	case KindConfiguration:
		return "configuration"
	case KindTransport:
		return "transport"
	case KindAPI:
		return "API"
	case KindRefusal:
		return "refusal"
	case KindDecode:
		return "decode"
	default:
		return "unknown"
	}
}

// Error is what a method returns when it does not return its value. Reach it with [errors.As] and
// read its Kind.
//
// A response outside 200 to 299 is always an error: [KindRefusal] when the request declares a
// refusal the response matches, [KindAPI] otherwise.
//
// The text of an error is written by this package alone and is safe to log. What the text leaves
// out is in the fields, for the code that needs it: the Response, the Refusal and the Cause. A
// Response is there only when one arrived, so check it for nil or read the Kind before using it.
type Error struct {
	// Kind says which error this is.
	Kind Kind
	// Message says what is wrong, for a configuration error and a decode error. This package
	// writes it. It is never the text of a transport's or a decoder's error. One message, for an
	// argument that cannot be written as JSON, ends with the encoder's reason, which is about
	// the value the caller passed.
	Message string
	// Cause is why the request did not complete, for a transport error. Its text is not part of
	// the error's text: it is another package's, and may name a host or repeat a URL.
	Cause error
	// Response is the response the error came from. A configuration or a transport error has none.
	Response *Response
	// Refusal is the decoded component of a refusal: a pointer to the type it was declared with.
	Refusal any
}

// Error says what went wrong, in words this package wrote. It never holds a token, a response
// body or a value from one, a base URL that was refused or a part of one, or the text of a
// transport's or a decoder's own error.
//
// A transport error says that the request did not complete and, when the cause is one of three
// this package can tell, which: it timed out, it was cancelled, or the connection was not made.
// It says nothing more of any other cause. The cause itself is reached with [errors.Is] and
// [errors.As].
func (e *Error) Error() string {
	switch e.Kind {
	case KindConfiguration:
		return "splicewire: the client is set up wrongly: " + e.Message
	case KindTransport:
		return "splicewire: the request did not complete" + why(e.Cause)
	case KindAPI:
		return fmt.Sprintf("splicewire: the API answered %d", e.Status())
	case KindRefusal:
		return fmt.Sprintf("splicewire: the request was refused (%d)", e.Status())
	case KindDecode:
		return "splicewire: the response could not be read: " + e.Message
	default:
		return "splicewire: an error of no kind"
	}
}

// GoString is the error as %#v prints it: the kind and the status of the response, 0 when there
// is none, and nothing else. Status is the method's value and not a field. Without this, %#v
// would print the fields, the message among them.
func (e *Error) GoString() string {
	if e == nil {
		return "(*runtime.Error)(nil)"
	}
	return fmt.Sprintf("&runtime.Error{Kind:%s, Status:%d}", e.Kind.goName(), e.Status())
}

// goName is the kind as Go source names it.
func (k Kind) goName() string {
	switch k {
	case KindConfiguration:
		return "runtime.KindConfiguration"
	case KindTransport:
		return "runtime.KindTransport"
	case KindAPI:
		return "runtime.KindAPI"
	case KindRefusal:
		return "runtime.KindRefusal"
	case KindDecode:
		return "runtime.KindDecode"
	default:
		return fmt.Sprintf("runtime.Kind(%d)", int(k))
	}
}

// why is what a transport error says of its cause: one of three things this package can tell, or
// nothing. The cause's own text is never part of it. A request that ran out of time while it was
// connecting timed out.
func why(cause error) string {
	var timed net.Error
	var operation *net.OpError
	switch {
	case errors.Is(cause, context.DeadlineExceeded), errors.As(cause, &timed) && timed.Timeout():
		return ": it timed out"
	case errors.Is(cause, context.Canceled):
		return ": it was cancelled"
	case errors.As(cause, &operation) && operation.Op == "dial":
		return ": the connection was not made"
	default:
		return ""
	}
}

// Unwrap is the cause of a transport error, so [errors.Is] finds a deadline or a cancellation and
// [errors.As] finds the error of the package that sent the request. For a refusal it is the
// decoded component when that is an error itself, so [errors.As] finds it.
func (e *Error) Unwrap() error {
	if e.Kind == KindRefusal {
		if component, ok := e.Refusal.(error); ok {
			return component
		}
		return nil
	}
	return e.Cause
}

// Status is the status of the response the error came from, or 0 when it has none.
func (e *Error) Status() int {
	if e.Response == nil {
		return 0
	}
	return e.Response.Status
}

func configError(format string, args ...any) *Error {
	return &Error{Kind: KindConfiguration, Message: fmt.Sprintf(format, args...)}
}

// AsRefusal is the declared refusal an error holds, when it holds one of type T. It works for a
// component that is not an error itself, which [errors.As] cannot be asked for.
func AsRefusal[T any](err error) (*T, bool) {
	var failed *Error
	if !errors.As(err, &failed) || failed.Kind != KindRefusal {
		return nil, false
	}
	component, ok := failed.Refusal.(*T)
	return component, ok
}

// Refusal is a refusal an operation declares: a response with this status whose body is a JSON
// object holding every required member decodes to its type.
type Refusal struct {
	status   int
	required []string
	name     string
	decode   func(body []byte) (any, bool)
}

// RefusalOf declares that a response with this status holding every required member is a T.
func RefusalOf[T any](status int, required ...string) Refusal {
	return Refusal{
		status:   status,
		required: append([]string(nil), required...),
		name:     reflect.TypeOf((*T)(nil)).Elem().String(),
		decode: func(body []byte) (any, bool) {
			component := new(T)
			if err := json.Unmarshal(body, component); err != nil {
				return nil, false
			}
			return component, true
		},
	}
}

// Status is the status this refusal answers with.
func (r Refusal) Status() int {
	return r.status
}

// Required is the members a body must hold to be this refusal.
func (r Refusal) Required() []string {
	return append([]string(nil), r.required...)
}

// String describes the refusal: its status, its type and the members it requires.
func (r Refusal) String() string {
	return fmt.Sprintf("refusal %d as %s requiring [%s]", r.status, r.name, strings.Join(r.required, " "))
}

// failure is the error for a response outside 200 to 299: the first declared refusal it matches,
// or an API error.
//
// A refusal matches when the status is its own, the body is a JSON object holding every member it
// requires, and the body decodes to its type. A member that is present and null counts as held. A
// body that fails any of the three is an API error, as it is in the PHP client.
func failure(refusals []Refusal, response *Response) *Error {
	unmatched := &Error{Kind: KindAPI, Response: response}
	var declared []Refusal
	for _, refusal := range refusals {
		if refusal.status == response.Status {
			declared = append(declared, refusal)
		}
	}
	if len(declared) == 0 {
		return unmatched
	}
	members, ok := object(response.Body)
	if !ok {
		return unmatched
	}
	for _, refusal := range declared {
		if !holdsEvery(members, refusal.required) {
			continue
		}
		if component, ok := refusal.decode(response.Body); ok {
			return &Error{Kind: KindRefusal, Response: response, Refusal: component}
		}
	}
	return unmatched
}

func holdsEvery(members map[string]json.RawMessage, required []string) bool {
	for _, member := range required {
		if _, held := members[member]; !held {
			return false
		}
	}
	return true
}
