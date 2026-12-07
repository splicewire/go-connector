package splicewire_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

// The tests of this file name no service, so they hold whatever API the generated half is of.
// example_test.go is the file that names the services of the API this module is committed for.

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

func TestNewIsTheGeneratedClientWithABearerToken(t *testing.T) {
	recorder := runtime.NewRecorder()
	var client *api.Client
	client, err := splicewire.New(
		"https://api.example.test/",
		splicewire.WithToken("secret-token"),
		splicewire.WithHTTPClient(recorder),
		splicewire.WithTimeout(time.Minute),
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sent := send(t, client, recorder)
	if got := sent.Header("authorization"); got != "Bearer secret-token" {
		t.Fatalf("got %q", got)
	}
	if sent.HasHeader("x-guest-token") {
		t.Fatalf("a bearer client sent a guest token")
	}
	if got := sent.URL(); got != "https://api.example.test/api/me" {
		t.Fatalf("got %q", got)
	}
	if _, limited := sent.Request.Context().Deadline(); !limited {
		t.Fatalf("the timeout was not put on the request")
	}
}

func TestNewWithoutATokenSendsNone(t *testing.T) {
	recorder := runtime.NewRecorder()
	client, err := splicewire.New("https://api.example.test", splicewire.WithHTTPClient(recorder))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sent := send(t, client, recorder)
	if sent.HasHeader("authorization") || sent.HasHeader("x-guest-token") {
		t.Fatalf("a client with no token sent one")
	}
}

func TestNewGuestIsTheGeneratedClientWithAGuestToken(t *testing.T) {
	recorder := runtime.NewRecorder()
	var client *api.Client
	client, err := splicewire.NewGuest("https://acme.example.test", "guest-token", splicewire.WithHTTPClient(recorder))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	sent := send(t, client, recorder)
	if got := sent.Header("x-guest-token"); got != "guest-token" {
		t.Fatalf("got %q", got)
	}
	if sent.HasHeader("authorization") {
		t.Fatalf("a guest client sent a bearer token")
	}
	if got := sent.URL(); got != "https://acme.example.test/api/me" {
		t.Fatalf("got %q", got)
	}
}

func TestTheGeneratedClientDoesNotPrintItsToken(t *testing.T) {
	client, err := splicewire.New("https://api.example.test", splicewire.WithToken("secret-token"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	guest, err := splicewire.NewGuest("https://acme.example.test", "guest-secret")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		for _, printed := range []string{
			fmt.Sprintf(verb, client),
			fmt.Sprintf(verb, *client),
			fmt.Sprintf(verb, guest),
			fmt.Sprintf(verb, *guest),
		} {
			for _, secret := range []string{
				"secret-token",
				"guest-secret",
				fmt.Sprintf("%x", "secret-token"),
				fmt.Sprintf("%x", "guest-secret"),
			} {
				if strings.Contains(printed, secret) {
					t.Fatalf("%s prints the token: %s", verb, printed)
				}
			}
		}
	}
}

func TestAClientThatCannotBeBuiltIsAConfigurationErrorAndNoClient(t *testing.T) {
	cases := map[string]func() (*api.Client, error){
		"a base URL that is not one": func() (*api.Client, error) {
			return splicewire.New("api.example.test")
		},
		"a blank bearer token": func() (*api.Client, error) {
			return splicewire.New("https://api.example.test", splicewire.WithToken(" "))
		},
		"a guest base URL that is not one": func() (*api.Client, error) {
			return splicewire.NewGuest("", "guest-token")
		},
		"a blank guest token": func() (*api.Client, error) {
			return splicewire.NewGuest("https://acme.example.test", "")
		},
		"a guest client with a bearer token": func() (*api.Client, error) {
			return splicewire.NewGuest("https://acme.example.test", "guest-token", splicewire.WithToken("secret-token"))
		},
	}

	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			client, err := build()
			if client != nil {
				t.Fatalf("a client was built")
			}
			var failure *runtime.Error
			if !errors.As(err, &failure) {
				t.Fatalf("got %v", err)
			}
			if failure.Kind != runtime.KindConfiguration {
				t.Fatalf("got kind %v", failure.Kind)
			}
		})
	}
}

// send puts one request through the generated client and gives back what the recorder kept.
func send(t *testing.T, client *api.Client, recorder *runtime.Recorder) runtime.Recorded {
	t.Helper()

	response, err := client.Do(context.Background(), runtime.NewRequest(runtime.MethodGet, "/api/me"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if response.Status != 200 {
		t.Fatalf("got status %d", response.Status)
	}

	sent, ok := recorder.Last()
	if !ok {
		t.Fatalf("nothing was sent")
	}
	return sent
}
