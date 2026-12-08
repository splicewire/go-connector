package runtime_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/splicewire/go-connector/runtime"
)

// The rule these tests hold: an error's text is written by the runtime alone and is safe to log.
// It never holds a token, a response body or a value from one, a base URL that was refused or a
// part of one, or the text of a transport's or a decoder's own error.

// hidden stands for what a log line must not hold. No text the runtime writes has it.
const hidden = "hunter2"

// verbs is each way a log line prints an error.
var verbs = []string{"%v", "%+v", "%s", "%q", "%#v", "%x", "%X"}

// silent checks that an error printed each way holds none of the secrets, as text or as hex.
func silent(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("there was no error to print")
	}
	printed := map[string]string{"Error()": err.Error()}
	for _, verb := range verbs {
		printed[verb] = fmt.Sprintf(verb, err)
	}
	for how, text := range printed {
		for _, secret := range secrets {
			for _, form := range []string{secret, fmt.Sprintf("%x", secret), fmt.Sprintf("%X", secret)} {
				if strings.Contains(text, form) {
					t.Fatalf("%s prints what the error should not hold: %s", how, text)
				}
			}
		}
	}
}

func TestAConfigurationErrorIsSafeToLog(t *testing.T) {
	for _, given := range []string{
		"https://api.example.test:" + hidden,
		"https://user:" + hidden + "@api.example.test",
		"https://api.example.test?token=" + hidden,
		"https://api.example.test#" + hidden,
		"ftp://" + hidden + ".example.test",
	} {
		_, err := runtime.New(given)

		failed(t, err, runtime.KindConfiguration)
		silent(t, err, hidden)
	}

	for _, option := range []runtime.Option{runtime.WithToken(hidden + "\n"), runtime.WithToken(hidden + "\x00tail")} {
		_, err := runtime.New(baseURL, option)

		failed(t, err, runtime.KindConfiguration)
		silent(t, err, hidden)
	}
}

func TestARequestThatCannotBeBuiltDoesNotRepeatItsURL(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodGet, "/api/frag\nments")
	runtime.Query(request, "q", hidden)

	_, err := client.Do(context.Background(), request)

	held := failed(t, err, runtime.KindConfiguration)
	equal(t, held.Message, "the request could not be built: its path does not make a URL")
	silent(t, err, hidden, token, "api.example.test")
	equal(t, len(recorder.Requests()), 0)
}

// measured is a record whose members a decoder reports on by quoting what the body held: a
// number that does not fit, a string where a number or a time has to be.
type measured struct {
	Count  int64       `json:"count"`
	Amount json.Number `json:"amount"`
	At     time.Time   `json:"at"`
}

func TestADecodeErrorNamesThePlaceAndTheTypeAndNothingOfTheBody(t *testing.T) {
	const tooLarge = "92233720368547758089"

	for _, member := range []string{
		`"count":"` + hidden + `"`,
		`"amount":"` + hidden + `"`,
		`"at":"` + hidden + `"`,
		`"count":` + tooLarge,
		`"count":1.` + tooLarge,
	} {
		record := answered(t, 200, `{"data":{`+member+`}}`)
		_, err := runtime.Data[measured](record)
		unreadable(t, err, record, "data does not decode as runtime_test.measured", tooLarge)

		list := answered(t, 200, `{"data":[{},{},{`+member+`}]}`)
		_, err = runtime.DataList[measured](list)
		unreadable(t, err, list, "data[2] does not decode as runtime_test.measured", tooLarge)

		whole := answered(t, 200, `{`+member+`}`)
		_, err = runtime.Decode[measured](whole)
		unreadable(t, err, whole, "the body does not decode as runtime_test.measured", tooLarge)
	}

	names := answered(t, 200, `{"data":{"`+hidden+`":3}}`)
	_, err := runtime.Data[map[string]string](names)
	unreadable(t, err, names, "data does not decode as map[string]string", tooLarge)

	_, err = runtime.Decode[[]measured](answered(t, 200, `{"`+hidden+`":true}`))
	equal(t, failed(t, err, runtime.KindDecode).Message, "the body does not decode as []runtime_test.measured")
	silent(t, err, hidden)
}

// unreadable checks a decode error: its message is this one exactly, no way of printing it holds
// what the body held, it has no cause, and the response is still on it for the code that wants
// the body.
func unreadable(t *testing.T, err error, response *runtime.Response, message string, secrets ...string) {
	t.Helper()
	held := failed(t, err, runtime.KindDecode)
	equal(t, held.Message, message)
	equal(t, err.Error(), "splicewire: the response could not be read: "+message)
	silent(t, err, append(secrets, hidden, token)...)
	equal(t, held.Cause == nil, true)
	equal(t, held.Unwrap() == nil, true)
	equal(t, held.Response, response)
}

// stalled is a transport's own error. It says it is a timeout, and its text is what no log
// should hold.
type stalled struct{}

func (stalled) Error() string   { return "no answer from " + hidden + ".internal" }
func (stalled) Timeout() bool   { return true }
func (stalled) Temporary() bool { return true }

func TestATransportErrorSaysOnlyWhatTheRuntimeCanTell(t *testing.T) {
	const completed = "splicewire: the request did not complete"
	asked := "https://api.example.test/api/fragments?token=" + hidden
	plain := errors.New(hidden + " is at 10.0.0.7")

	for _, one := range []struct {
		cause error
		text  string
	}{
		{plain, completed},
		{fmt.Errorf("sending for %s: %w", hidden, plain), completed},
		{&url.Error{Op: "Get", URL: asked, Err: plain}, completed},
		{&net.OpError{Op: "read", Net: "tcp", Err: plain}, completed},
		{&url.Error{Op: "Get", URL: asked, Err: &net.OpError{Op: "write", Net: "tcp", Err: plain}}, completed},
		// A cause that is a value and not a pointer: printed field by field, %#v would spell it out.
		{net.InvalidAddrError(hidden + ".internal"), completed},
		{tls.RecordHeaderError{Msg: "a record from " + hidden}, completed},

		{context.DeadlineExceeded, completed + ": it timed out"},
		{&url.Error{Op: "Get", URL: asked, Err: context.DeadlineExceeded}, completed + ": it timed out"},
		{stalled{}, completed + ": it timed out"},
		{fmt.Errorf("reading from %s: %w", hidden, stalled{}), completed + ": it timed out"},
		{&net.OpError{Op: "read", Net: "tcp", Err: stalled{}}, completed + ": it timed out"},
		// A connection that ran out of time while it was being made timed out.
		{&url.Error{Op: "Get", URL: asked, Err: &net.OpError{Op: "dial", Net: "tcp", Err: stalled{}}}, completed + ": it timed out"},

		{context.Canceled, completed + ": it was cancelled"},
		{&url.Error{Op: "Get", URL: asked, Err: context.Canceled}, completed + ": it was cancelled"},
		{fmt.Errorf("asked by %s: %w", hidden, context.Canceled), completed + ": it was cancelled"},

		{&net.OpError{Op: "dial", Net: "tcp", Err: plain}, completed + ": the connection was not made"},
		{&url.Error{Op: "Get", URL: asked, Err: &net.OpError{Op: "dial", Net: "tcp", Err: plain}}, completed + ": the connection was not made"},
	} {
		client, recorder := bearer(t)
		recorder.Fail(one.cause)

		_, err := client.Do(context.Background(), get())

		held := failed(t, err, runtime.KindTransport)
		equal(t, err.Error(), one.text)
		silent(t, err, hidden, token, "10.0.0.7", "api.example.test")
		same(t, held.Cause, one.cause)
		equal(t, errors.Is(err, one.cause), true)
		equal(t, held.Response == nil, true)
	}

	equal(t, (&runtime.Error{Kind: runtime.KindTransport}).Error(), completed)
}

func TestTheCauseOfATransportErrorIsStillReached(t *testing.T) {
	plain := errors.New(hidden + " hung up")
	dialled := &net.OpError{Op: "dial", Net: "tcp", Err: plain}
	asked := &url.Error{Op: "Get", URL: "https://api.example.test/api/fragments?token=" + hidden, Err: dialled}
	client, recorder := bearer(t)
	recorder.Fail(asked)

	_, err := client.Do(context.Background(), get())
	wrapped := fmt.Errorf("listing the fragments: %w", err)

	for _, reached := range []error{err, wrapped} {
		equal(t, errors.Is(reached, plain), true)
		var operation *net.OpError
		equal(t, errors.As(reached, &operation), true)
		equal(t, operation, dialled)
		var request *url.Error
		equal(t, errors.As(reached, &request), true)
		equal(t, request, asked)
		silent(t, reached, hidden)
	}
	equal(t, wrapped.Error(), "listing the fragments: splicewire: the request did not complete: the connection was not made")

	for cause, sentinel := range map[error]error{
		fmt.Errorf("gave up on %s: %w", hidden, context.DeadlineExceeded): context.DeadlineExceeded,
		fmt.Errorf("left %s: %w", hidden, context.Canceled):               context.Canceled,
	} {
		client, recorder := bearer(t)
		recorder.Fail(cause)

		_, err := client.Do(context.Background(), get())

		equal(t, errors.Is(err, sentinel), true)
		equal(t, errors.Unwrap(err), cause)
		silent(t, err, hidden)
	}
}

func TestAnErrorPrintedAsGoSyntaxIsItsKindAndItsStatus(t *testing.T) {
	client, recorder := bearer(t)
	recorder.Fail(errors.New(hidden))
	_, dropped := client.Do(context.Background(), get())
	_, misbuilt := runtime.New("https://api.example.test:" + hidden)
	_, unread := runtime.Data[measured](answered(t, 201, `{"data":{"amount":"`+hidden+`"}}`))

	for printed, err := range map[string]error{
		"&runtime.Error{Kind:runtime.KindConfiguration, Status:0}": misbuilt,
		"&runtime.Error{Kind:runtime.KindTransport, Status:0}":     dropped,
		"&runtime.Error{Kind:runtime.KindAPI, Status:503}":         refused(t, get(), 503, hidden),
		"&runtime.Error{Kind:runtime.KindRefusal, Status:409}":     refused(t, guarded(), 409, `{"code":"`+hidden+`","detail":null}`),
		"&runtime.Error{Kind:runtime.KindDecode, Status:201}":      unread,
		"&runtime.Error{Kind:runtime.Kind(0), Status:0}":           &runtime.Error{},
		"&runtime.Error{Kind:runtime.Kind(9), Status:0}":           &runtime.Error{Kind: runtime.Kind(9), Message: hidden},
	} {
		equal(t, fmt.Sprintf("%#v", err), printed)
	}

	var none *runtime.Error
	equal(t, fmt.Sprintf("%#v", none), "(*runtime.Error)(nil)")
}
