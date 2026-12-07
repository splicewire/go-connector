package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/splicewire/go-connector/runtime"
)

const (
	baseURL = "https://api.example.test/"
	token   = "secret-token"
)

// bearer is a bearer client that sends through a new recorder.
func bearer(t *testing.T) (*runtime.Client, *runtime.Recorder) {
	t.Helper()
	recorder := runtime.NewRecorder()
	client, err := runtime.New(baseURL, runtime.WithToken(token), runtime.WithHTTPClient(recorder))
	noError(t, err)
	return client, recorder
}

// get is a request with no argument.
func get() *runtime.Request {
	return runtime.NewRequest(runtime.MethodGet, "/api/fragments")
}

// send sends a request that has to succeed.
func send(t *testing.T, client *runtime.Client, request *runtime.Request) *runtime.Response {
	t.Helper()
	response, err := client.Do(context.Background(), request)
	noError(t, err)
	return response
}

// sent is the request a recorder was given last.
func sent(t *testing.T, recorder *runtime.Recorder) runtime.Recorded {
	t.Helper()
	recorded, ok := recorder.Last()
	if !ok {
		t.Fatalf("nothing was sent")
	}
	return recorded
}

// answered is the response a bearer client reads when the API answers with this status and body.
func answered(t *testing.T, status int, body string) *runtime.Response {
	t.Helper()
	client, recorder := bearer(t)
	recorder.Answer(runtime.NewResponse(status, []byte(body)))
	return send(t, client, get())
}

// refused is the error a bearer client returns when the API answers a request with this status
// and body.
func refused(t *testing.T, request *runtime.Request, status int, body string) error {
	t.Helper()
	client, recorder := bearer(t)
	recorder.Answer(runtime.NewResponse(status, []byte(body)))
	response, err := client.Do(context.Background(), request)
	if err == nil {
		t.Fatalf("the request succeeded with %d", response.Status)
	}
	return err
}

// failed checks that an error is one of the five kinds, and returns it.
func failed(t *testing.T, err error, kind runtime.Kind) *runtime.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("there was no error, and a %s error was expected", kind)
	}
	var held *runtime.Error
	if !errors.As(err, &held) {
		t.Fatalf("the error is not a *runtime.Error: %v", err)
	}
	if held.Kind != kind {
		t.Fatalf("the error is a %s error, and a %s error was expected: %v", held.Kind, kind, err)
	}
	return held
}

// misconfigured checks that an error is a configuration error whose message holds this text.
func misconfigured(t *testing.T, err error, part string) {
	t.Helper()
	held := failed(t, err, runtime.KindConfiguration)
	if !strings.Contains(held.Message, part) {
		t.Fatalf("the message %q does not hold %q", held.Message, part)
	}
	if held.Response != nil {
		t.Fatalf("a configuration error holds a response")
	}
}

// undecodable checks that an error is a decode error whose message holds this text, and that it
// carries the response.
func undecodable(t *testing.T, err error, part string) *runtime.Error {
	t.Helper()
	held := failed(t, err, runtime.KindDecode)
	if !strings.Contains(held.Message, part) {
		t.Fatalf("the message %q does not hold %q", held.Message, part)
	}
	if held.Response == nil {
		t.Fatalf("a decode error holds no response")
	}
	return held
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func equal[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// sameJSON checks that two JSON texts hold the same value.
func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("%q is not JSON: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("%q is not JSON: %v", want, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func ptr[T any](value T) *T {
	return &value
}

func bytesReader(content []byte) *bytes.Reader {
	return bytes.NewReader(content)
}
