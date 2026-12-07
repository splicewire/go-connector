package splicewire_test

import (
	"context"
	"testing"
	"time"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/runtime"
)

func TestTheOptionsNamedHereSetUpARuntimeClient(t *testing.T) {
	recorder := runtime.NewRecorder()
	client, err := runtime.New(
		"https://api.example.test/",
		splicewire.WithToken("secret-token"),
		splicewire.WithHTTPClient(recorder),
		splicewire.WithTimeout(time.Minute),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := client.Do(context.Background(), runtime.NewRequest(runtime.MethodGet, "/api/me")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sent, ok := recorder.Last()
	if !ok {
		t.Fatalf("nothing was sent")
	}
	if got := sent.Header("authorization"); got != "Bearer secret-token" {
		t.Fatalf("got %q", got)
	}
	if got := sent.URL(); got != "https://api.example.test/api/me" {
		t.Fatalf("got %q", got)
	}
	if _, limited := sent.Request.Context().Deadline(); !limited {
		t.Fatalf("the timeout was not put on the request")
	}
}
