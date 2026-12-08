package splicewirelaravel_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
	"github.com/splicewire/go-connector/splicewirelaravel"
)

// These tests name services of the API this module is committed for, as example_test.go of the
// client's module does. The host and the tokens are made up, and no test reaches further than
// 127.0.0.1.

const (
	baseURL = "https://api.splicewire.test"
	token   = "made-up-token"
)

// settings puts the package's environment in front of a test's own options.
func settings(with ...laraveltest.Option) []laraveltest.Option {
	return append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"SPLICEWIRE_BASE_URL": baseURL,
			"SPLICEWIRE_TOKEN":    token,
		}),
	}, with...)
}

// options is an application with the package installed and one route of its own that calls the
// client.
func options(configure ...func(cfg *splicewirelaravel.Config)) laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{splicewirelaravel.New(configure...)},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/tags", func(r *web.Request) *web.Response {
					tags, err := splicewirelaravel.From(r).Tags.ListTag(r, api.TagsListTagInput{})
					if err != nil {
						return web.Fail(err)
					}
					names := make([]string, 0, len(tags))
					for _, tag := range tags {
						names = append(names, tag.Name)
					}

					return web.Text(strings.Join(names, ", "))
				})
			},
		},
	}
}

func newApp(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, options(), settings(with...)...)
}

// built returns the request the client builds for a call, read from the runtime's own recorder.
// What Laravel's fake or a listener receives is compared with it, so a test fails when the
// transport changes a request on its way through.
func built(t testing.TB, call func(client *api.Client)) runtime.Recorded {
	t.Helper()

	recorder := runtime.NewRecorder()
	client, err := splicewire.New(baseURL, splicewire.WithToken(token), splicewire.WithHTTPClient(recorder))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	call(client)

	request, ok := recorder.Last()
	if !ok {
		t.Fatal("the call sent nothing to the recorder")
	}

	return request
}

// only returns the one request the fake recorded.
func only(t testing.TB, fake *httpclienttest.Fake) *httpclienttest.Request {
	t.Helper()

	sent := fake.Sent()
	if len(sent) != 1 {
		t.Fatalf("the fake recorded %d requests, want 1", len(sent))
	}

	return sent[0]
}

func TestTheFakeAnswersARead(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/beam/taxonomy/tags*", httpclienttest.JSON(map[string]any{
			"data": []map[string]any{{"id": "t1", "name": "First"}, {"id": "t2", "name": "Second"}},
		})).
		PreventStrayRequests()

	input := api.TagsListTagInput{
		PerPage: runtime.Ptr[int64](50),
		Filter:  map[string]string{"name": "First"},
	}
	tags, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), input)
	if err != nil {
		t.Fatalf("ListTag: %v", err)
	}
	if len(tags) != 2 || tags[0].ID != "t1" || tags[0].Name != "First" || tags[1].Name != "Second" {
		t.Errorf("the client returned %+v, want the two faked tags", tags)
	}

	sent := only(t, fake)
	if sent.Method != http.MethodGet {
		t.Errorf("method %q, want GET", sent.Method)
	}
	if want := baseURL + "/beam/taxonomy/tags?perPage=50&filter%5Bname%5D=First"; sent.URL != want {
		t.Errorf("URL %q, want %q", sent.URL, want)
	}
	want := built(t, func(client *api.Client) {
		_, _ = client.Tags.ListTag(context.Background(), input)
	})
	if sent.URL != want.Request.URL.String() {
		t.Errorf("URL %q, want the one the client built: %q", sent.URL, want.Request.URL.String())
	}
	if !sent.HasHeader("Authorization", "Bearer "+token) {
		t.Errorf("Authorization %q, want the bearer token", sent.Header.Get("Authorization"))
	}
	if !sent.HasHeader("Accept", "application/json") {
		t.Errorf("Accept %q, want application/json", sent.Header.Get("Accept"))
	}
	if len(sent.Body) != 0 {
		t.Errorf("a read sent a body of %d bytes", len(sent.Body))
	}
}

func TestTheFakeSeesAWrite(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/splice/tower/threads", httpclienttest.JSON(map[string]any{
			"data": map[string]any{"id": "th1", "title": "A made-up thread"},
		}).WithStatus(http.StatusCreated)).
		PreventStrayRequests()

	input := api.ThreadCreateThreadInput{Title: runtime.Ptr("A made-up thread")}
	thread, err := splicewirelaravel.From(app.Context()).Thread.CreateThread(app.Context(), input)
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if thread.ID != "th1" || thread.Title == nil || *thread.Title != "A made-up thread" {
		t.Errorf("the client returned %+v, want the faked thread", thread)
	}
	want := built(t, func(client *api.Client) {
		_, _ = client.Thread.CreateThread(context.Background(), input)
	})

	sent := only(t, fake)
	if sent.Method != http.MethodPost || sent.URL != baseURL+"/splice/tower/threads" {
		t.Errorf("sent %s %s, want POST %s/splice/tower/threads", sent.Method, sent.URL, baseURL)
	}
	if !sent.HasHeader("Content-Type", "application/json") {
		t.Errorf("Content-Type %q, want application/json", sent.Header.Get("Content-Type"))
	}
	if len(want.Body) == 0 || !bytes.Equal(sent.Body, want.Body) {
		t.Errorf("body %s, want the bytes the client built: %s", sent.Body, want.Body)
	}
	if title := sent.Data()["title"]; title != "A made-up thread" {
		t.Errorf("the fake reads the title as %v", title)
	}
}

func TestTheFakeSeesAnUpload(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/splice/tower/fragments/attach", httpclienttest.JSON(map[string]any{
			"data": map[string]any{"id": "f1"},
		})).
		PreventStrayRequests()

	_, err := splicewirelaravel.From(app.Context()).Fragments.Attach(app.Context(), api.FragmentsCreateAttachInput{
		File: runtime.File{Name: "notes.txt", Content: []byte("made-up notes"), ContentType: "text/plain"},
	})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}

	sent := only(t, fake)
	if !strings.HasPrefix(sent.Header.Get("Content-Type"), "multipart/form-data; boundary=") {
		t.Errorf("Content-Type %q, want multipart/form-data with a boundary", sent.Header.Get("Content-Type"))
	}
	if len(sent.Files) != 1 {
		t.Fatalf("the fake read %d files, want 1", len(sent.Files))
	}
	file := sent.Files[0]
	if file.Field != "file" || file.Name != "notes.txt" || file.ContentType != "text/plain" {
		t.Errorf("file part %q named %q as %q, want file, notes.txt and text/plain", file.Field, file.Name, file.ContentType)
	}
	if string(file.Contents) != "made-up notes" {
		t.Errorf("file contents %q, want the bytes that were given", file.Contents)
	}
}

func TestAFakedRefusalIsTheTypedRefusal(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/*", httpclienttest.JSON(map[string]any{
			"code":           "binding_absent",
			"detail":         "No Arranger is bound for this tenant.",
			"stage":          nil,
			"attempts":       nil,
			"refusal_reason": nil,
			"members":        []any{},
		}).WithStatus(http.StatusUnprocessableEntity)).
		PreventStrayRequests()

	_, err := splicewirelaravel.From(app.Context()).Compositions.Augmentation(
		app.Context(),
		"c1",
		api.CompositionsAugmentationCompositionInput{},
	)

	var refused *api.AugmentationErrorDataCfe0392f
	if !errors.As(err, &refused) {
		t.Fatalf("got %v, want the declared refusal", err)
	}
	if refused.Code != api.AugmentationErrorCode1dbbf543BindingAbsent {
		t.Errorf("refusal code %q, want binding_absent", refused.Code)
	}

	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindRefusal || failure.Status() != 422 {
		t.Errorf("got %v, want a refusal error with status 422", err)
	}
	fake.AssertSentCount(1)
}

func TestAFakedFailedConnectionIsATransportError(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/*", httpclienttest.FailedConnection()).
		PreventStrayRequests()

	_, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{})

	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindTransport {
		t.Fatalf("got %v, want a transport error", err)
	}
	var connection *httpclient.ConnectionError
	if !errors.As(err, &connection) {
		t.Errorf("the cause is %v, want Laravel's connection error", failure.Cause)
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("the error holds the token: %v", err)
	}
	// Laravel's error names the URL. The client's text is its own and repeats none of it.
	if err.Error() != "splicewire: the request did not complete" {
		t.Errorf("the error reads %q, want the client's own words and none of Laravel's", err)
	}
	fake.AssertSentCount(1)
}

func TestAStrayRequestIsRefusedAndNotSent(t *testing.T) {
	app := newApp(t)
	httpclienttest.New(app).
		Respond("another-host.test/*", httpclienttest.Status(http.StatusOK)).
		PreventStrayRequests()

	_, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{})

	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindTransport {
		t.Fatalf("got %v, want a transport error", err)
	}
	if !errors.Is(err, httpclient.ErrNotFaked) {
		t.Errorf("the cause is %v, want httpclient.ErrNotFaked", failure.Cause)
	}
	if err.Error() != "splicewire: the request did not complete" {
		t.Errorf("the error reads %q, want the client's own words and none of Laravel's", err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/*", httpclienttest.Status(http.StatusFound).
			WithHeader("Location", "https://another-host.test/elsewhere")).
		Respond("another-host.test/*", httpclienttest.JSON(map[string]any{"data": []any{}})).
		PreventStrayRequests()

	_, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{})

	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindAPI || failure.Status() != http.StatusFound {
		t.Fatalf("got %v, want the API error with status 302", err)
	}
	if location := failure.Response.Header("Location"); location != "https://another-host.test/elsewhere" {
		t.Errorf("Location %q, want the one the answer named", location)
	}

	sent := only(t, fake)
	if !strings.HasPrefix(sent.URL, baseURL+"/") {
		t.Errorf("the one request went to %s, want the API's host", sent.URL)
	}
}

func TestARequestIsSentOnceWhateverTheApplicationRetries(t *testing.T) {
	retrying := options()
	retrying.HTTP = func(client *httpclient.Client) *httpclient.Client {
		return client.Retry(3, time.Millisecond)
	}
	app := laraveltest.New(t, retrying, settings()...)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/*", httpclienttest.Text("down for a moment").
			WithStatus(http.StatusServiceUnavailable)).
		PreventStrayRequests()

	_, err := splicewirelaravel.From(app.Context()).Thread.CreateThread(app.Context(), api.ThreadCreateThreadInput{
		Title: runtime.Ptr("A made-up thread"),
	})

	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindAPI || failure.Status() != 503 {
		t.Fatalf("got %v, want the API error with status 503", err)
	}
	if failure.Response.Text() != "down for a moment" {
		t.Errorf("the error's response reads %q, want the faked body", failure.Response.Text())
	}
	fake.AssertSentCount(1)
}

func TestARouteOfTheApplicationUsesTheClient(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/beam/taxonomy/tags*", httpclienttest.JSON(map[string]any{
			"data": []map[string]any{{"id": "t1", "name": "First"}, {"id": "t2", "name": "Second"}},
		})).
		PreventStrayRequests()

	app.Get("/tags").AssertOK().AssertSee("First, Second")

	fake.AssertSent(func(sent *httpclienttest.Request) bool {
		return sent.Method == http.MethodGet &&
			sent.URL == baseURL+"/beam/taxonomy/tags" &&
			sent.HasHeader("Authorization", "Bearer "+token)
	})
	fake.AssertSentCount(1)
}

func TestAConfigureFunctionChangesTheSettings(t *testing.T) {
	changed := options(func(cfg *splicewirelaravel.Config) {
		cfg.BaseURL = "https://tenant.splicewire.test"
		cfg.SetToken("")
	})
	app := laraveltest.New(t, changed, settings()...)
	fake := httpclienttest.New(app).
		Respond("tenant.splicewire.test/*", httpclienttest.JSON(map[string]any{"data": []any{}})).
		PreventStrayRequests()

	if _, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{}); err != nil {
		t.Fatalf("ListTag: %v", err)
	}

	sent := only(t, fake)
	if sent.URL != "https://tenant.splicewire.test/beam/taxonomy/tags" {
		t.Errorf("URL %q, want the host the function set", sent.URL)
	}
	if authorization := sent.Header.Get("Authorization"); authorization != "" {
		t.Errorf("Authorization %q, want none for a client with no token", authorization)
	}
}

func TestAGuestClientBuiltByHandSendsThroughTheFake(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("acme.splicewire.test/*", httpclienttest.JSON(map[string]any{"data": []any{}})).
		PreventStrayRequests()

	guest, err := splicewire.NewGuest(
		"https://acme.splicewire.test",
		"made-up-guest-token",
		splicewire.WithHTTPClient(splicewirelaravel.Transport{}),
	)
	if err != nil {
		t.Fatalf("NewGuest: %v", err)
	}
	if _, err := guest.Tags.ListTag(app.Context(), api.TagsListTagInput{}); err != nil {
		t.Fatalf("ListTag: %v", err)
	}

	sent := only(t, fake)
	if !sent.HasHeader("X-Guest-Token", "made-up-guest-token") {
		t.Errorf("X-Guest-Token %q, want the guest token", sent.Header.Get("X-Guest-Token"))
	}
	if authorization := sent.Header.Get("Authorization"); authorization != "" {
		t.Errorf("Authorization %q, want none for a guest client", authorization)
	}
}

// The control: this is the client the fake does not see, which is why the package exists. The
// request reaches a listener on 127.0.0.1 although the fake refuses every request it is shown.
func TestAClientOnItsOwnHTTPClientIsNotSeenByTheFake(t *testing.T) {
	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"t1","name":"From the listener"}]}`)
	}))
	defer server.Close()

	app := newApp(t)
	fake := httpclienttest.New(app).PreventStrayRequests()

	own, err := splicewire.New(server.URL, splicewire.WithToken(token))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	tags, err := own.Tags.ListTag(app.Context(), api.TagsListTagInput{})
	if err != nil {
		t.Fatalf("ListTag: %v", err)
	}
	if len(tags) != 1 || tags[0].Name != "From the listener" {
		t.Errorf("the client returned %+v, want the listener's tag", tags)
	}
	if count := received.Load(); count != 1 {
		t.Errorf("the listener received %d requests, want 1", count)
	}
	fake.AssertNothingSent()
}

// With no fake installed the same client sends for real, through Laravel's HTTP client.
func TestARequestReachesAListenerThroughLaravelsHTTPClient(t *testing.T) {
	type arrival struct {
		method, target, body string
		header               http.Header
	}
	arrivals := make(chan arrival, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read, _ := io.ReadAll(r.Body)
		arrivals <- arrival{r.Method, r.URL.RequestURI(), string(read), r.Header.Clone()}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"data":{"id":"th1","title":"A made-up thread"}}`)
	}))
	defer server.Close()

	local := options(func(cfg *splicewirelaravel.Config) { cfg.BaseURL = server.URL })
	app := laraveltest.New(t, local, settings()...)

	input := api.ThreadCreateThreadInput{Title: runtime.Ptr("A made-up thread")}
	thread, err := splicewirelaravel.From(app.Context()).Thread.CreateThread(app.Context(), input)
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	if thread.ID != "th1" {
		t.Errorf("the client returned %+v, want the listener's thread", thread)
	}
	want := built(t, func(client *api.Client) {
		_, _ = client.Thread.CreateThread(context.Background(), input)
	})

	got := <-arrivals
	if got.method != http.MethodPost || got.target != "/splice/tower/threads" {
		t.Errorf("the listener received %s %s, want POST /splice/tower/threads", got.method, got.target)
	}
	if len(want.Body) == 0 || got.body != string(want.Body) {
		t.Errorf("the listener received %s, want the bytes the client built: %s", got.body, want.Body)
	}
	if contentType := got.header.Get("Content-Type"); contentType != "application/json" {
		t.Errorf("Content-Type %q, want application/json", contentType)
	}
	if got.header.Get("Authorization") != "Bearer "+token || got.header.Get("Accept") != "application/json" {
		t.Errorf("the listener received Authorization %q and Accept %q",
			got.header.Get("Authorization"), got.header.Get("Accept"))
	}
	if named := got.header.Values("User-Agent"); len(named) != 1 || named[0] != runtime.UserAgent {
		t.Errorf("User-Agent %q, want the client's name alone: %s", named, runtime.UserAgent)
	}
}

func TestARequestThatOutlivesItsLimitFails(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)

	slow := options(func(cfg *splicewirelaravel.Config) {
		cfg.BaseURL = server.URL
		cfg.Timeout = 50 * time.Millisecond
	})
	app := laraveltest.New(t, slow, settings()...)

	started := time.Now()
	_, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{})

	var failure *runtime.Error
	if !errors.As(err, &failure) || failure.Kind != runtime.KindTransport {
		t.Fatalf("got %v, want a transport error", err)
	}
	var connection *httpclient.ConnectionError
	if !errors.As(err, &connection) || !connection.Timeout() {
		t.Errorf("the cause is %v, want Laravel's timeout", failure.Cause)
	}
	if err.Error() != "splicewire: the request did not complete: it timed out" {
		t.Errorf("the error reads %q, want the client's own words for a timeout", err)
	}
	if waited := time.Since(started); waited > 10*time.Second {
		t.Errorf("the request took %s to fail, want about its 50 ms limit", waited)
	}
}

func TestTheApplicationRefusesToStartWithoutABaseURL(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Env:      config.NewEnv(map[string]string{"APP_ENV": "testing"}),
		Packages: []laravel.Package{splicewirelaravel.New()},
	})
	if err == nil || !strings.Contains(err.Error(), "SPLICEWIRE_BASE_URL is not set") {
		t.Errorf("got %v, want the error that names SPLICEWIRE_BASE_URL", err)
	}
}

func TestTheApplicationDoesNotRepeatABaseURLItRefuses(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV":             "testing",
			"SPLICEWIRE_BASE_URL": "https://api.splicewire.test:hunter2",
		}),
		Packages: []laravel.Package{splicewirelaravel.New()},
	})
	if err == nil || !strings.Contains(err.Error(), "splicewirelaravel: splicewire: the client is set up wrongly: the base URL is not a URL") {
		t.Fatalf("got %v, want the client's refusal of the base URL", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the error repeats what the base URL held: %v", err)
	}
}

func TestTheApplicationRefusesToStartWithALimitOfNothing(t *testing.T) {
	_, err := laravel.New(laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV":                 "testing",
			"SPLICEWIRE_BASE_URL":     baseURL,
			"SPLICEWIRE_HTTP_TIMEOUT": "0",
		}),
		Packages: []laravel.Package{splicewirelaravel.New()},
	})
	if err == nil || !strings.Contains(err.Error(), "SPLICEWIRE_HTTP_TIMEOUT must be longer than nothing") {
		t.Errorf("got %v, want the error that names SPLICEWIRE_HTTP_TIMEOUT", err)
	}
}

// The settings reach the application's own code, in the function it gives New. Nothing it does
// with them there may print the token.
func TestTheSettingsDoNotPrintTheirToken(t *testing.T) {
	var seen splicewirelaravel.Config
	app := laraveltest.New(t, options(func(cfg *splicewirelaravel.Config) { seen = *cfg }), settings()...)
	_ = app

	if !seen.HasToken() {
		t.Fatal("the settings hold no token, so this test would prove nothing")
	}
	type holder struct {
		name string
		cfg  splicewirelaravel.Config
		at   *splicewirelaravel.Config
	}
	held := holder{name: "held", cfg: seen, at: &seen}
	printed := []string{}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		for _, value := range []any{seen, &seen, held, &held, []splicewirelaravel.Config{seen}, map[string]any{"cfg": seen}} {
			printed = append(printed, fmt.Sprintf(verb, value))
		}
	}
	for _, value := range []any{seen, &seen, map[string]any{"cfg": seen}} {
		document, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		printed = append(printed, string(document))
	}
	var text, document bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("settings", "cfg", seen, "at", &seen, "held", held)
	slog.New(slog.NewJSONHandler(&document, nil)).Info("settings", "cfg", seen, "at", &seen, "held", held)
	printed = append(printed, text.String(), document.String())

	for _, line := range printed {
		for _, secret := range []string{token, fmt.Sprintf("%x", token), fmt.Sprintf("%X", token)} {
			if strings.Contains(line, secret) {
				t.Fatalf("the settings print the token: %s", line)
			}
		}
	}
	want := "splicewire settings for https://api.splicewire.test (bearer token, 3m0s a request)"
	if seen.String() != want {
		t.Errorf("String() is %q, want %q", seen.String(), want)
	}

	seen.SetToken("")
	if seen.HasToken() {
		t.Error("an empty token is still a token")
	}
	want = "splicewire settings for https://api.splicewire.test (no token, 3m0s a request)"
	if seen.String() != want {
		t.Errorf("String() is %q, want %q", seen.String(), want)
	}
}

func TestAConfigureFunctionSetsTheToken(t *testing.T) {
	changed := options(func(cfg *splicewirelaravel.Config) { cfg.SetToken("another-made-up-token") })
	app := laraveltest.New(t, changed, settings()...)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/*", httpclienttest.JSON(map[string]any{"data": []any{}})).
		PreventStrayRequests()

	if _, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{}); err != nil {
		t.Fatalf("ListTag: %v", err)
	}

	if authorization := only(t, fake).Header.Get("Authorization"); authorization != "Bearer another-made-up-token" {
		t.Error("the request does not carry the token the function set")
	}
}

// Laravel's HTTP client names itself on a request that names no one. The client's request names
// the client, so that is the one name the fake, and the API, see.
func TestARequestThroughTheFakeCarriesTheClientsName(t *testing.T) {
	app := newApp(t)
	fake := httpclienttest.New(app).
		Respond("api.splicewire.test/*", httpclienttest.JSON(map[string]any{"data": []any{}})).
		PreventStrayRequests()

	if _, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{}); err != nil {
		t.Fatalf("ListTag: %v", err)
	}

	if named := only(t, fake).Header.Values("User-Agent"); len(named) != 1 || named[0] != runtime.UserAgent {
		t.Errorf("User-Agent %q, want the client's name alone: %s", named, runtime.UserAgent)
	}
}

// An application can give its HTTP client a User-Agent of its own. The client's request carries
// one already, so the application's is not the one sent. A default header that the request does
// not carry applies, and so does a hook, which runs after both.
func TestTheClientsNameIsSentInPlaceOfTheApplications(t *testing.T) {
	sentBy := func(t *testing.T, change func(client *httpclient.Client) *httpclient.Client) *httpclienttest.Request {
		t.Helper()

		named := options()
		named.HTTP = change
		app := laraveltest.New(t, named, settings()...)
		fake := httpclienttest.New(app).
			Respond("api.splicewire.test/*", httpclienttest.JSON(map[string]any{"data": []any{}})).
			PreventStrayRequests()
		if _, err := splicewirelaravel.From(app.Context()).Tags.ListTag(app.Context(), api.TagsListTagInput{}); err != nil {
			t.Fatalf("ListTag: %v", err)
		}

		return only(t, fake)
	}

	sent := sentBy(t, func(client *httpclient.Client) *httpclient.Client {
		return client.UserAgent("made-up-application/1.0").Header("X-Made-Up", "from the application")
	})
	if named := sent.Header.Values("User-Agent"); len(named) != 1 || named[0] != runtime.UserAgent {
		t.Errorf("User-Agent %q, want the client's name alone: %s", named, runtime.UserAgent)
	}
	if made := sent.Header.Get("X-Made-Up"); made != "from the application" {
		t.Errorf("X-Made-Up %q, want the application's default header", made)
	}

	hooked := sentBy(t, func(client *httpclient.Client) *httpclient.Client {
		return client.BeforeSending(func(request *http.Request) error {
			request.Header.Set("User-Agent", "made-up-hook/1.0")

			return nil
		})
	})
	if named := hooked.Header.Values("User-Agent"); len(named) != 1 || named[0] != "made-up-hook/1.0" {
		t.Errorf("User-Agent %q, want the one the application's hook set", named)
	}
}
