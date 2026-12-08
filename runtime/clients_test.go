package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/splicewire/go-connector/runtime"
)

// doerFunc is a function as an HTTP client.
type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestABearerClientSendsItsTokenAndAcceptsJSON(t *testing.T) {
	client, recorder := bearer(t)

	send(t, client, get())

	recorded := sent(t, recorder)
	equal(t, recorded.Header("authorization"), "Bearer secret-token")
	equal(t, recorded.Header("accept"), "application/json")
	equal(t, recorded.HasHeader("x-guest-token"), false)
}

func TestAClientWithNoTokenSendsNoToken(t *testing.T) {
	recorder := runtime.NewRecorder()
	client, err := runtime.New(baseURL, runtime.WithHTTPClient(recorder))
	noError(t, err)

	send(t, client, get())

	recorded := sent(t, recorder)
	equal(t, recorded.HasHeader("authorization"), false)
	equal(t, recorded.HasHeader("x-guest-token"), false)
	equal(t, recorded.Header("accept"), "application/json")
}

func TestAGuestClientSendsTheGuestTokenAndNeverABearer(t *testing.T) {
	recorder := runtime.NewRecorder()
	client, err := runtime.NewGuest("https://acme.example.test", "guest-token", runtime.WithHTTPClient(recorder))
	noError(t, err)

	send(t, client, get())

	recorded := sent(t, recorder)
	equal(t, recorded.Header("x-guest-token"), "guest-token")
	equal(t, recorded.HasHeader("authorization"), false)
	equal(t, recorded.Header("accept"), "application/json")
}

func TestTheGuestConstructorBuildsAClientForTheTenantHost(t *testing.T) {
	recorder := runtime.NewRecorder()
	client, err := runtime.NewGuest(" https://acme.example.test/ ", "guest-token", runtime.WithHTTPClient(recorder))
	noError(t, err)

	send(t, client, get())

	equal(t, client.BaseURL(), "https://acme.example.test")
	equal(t, sent(t, recorder).URL(), "https://acme.example.test/api/fragments")
}

func TestAGuestClientRefusesAnEmptyToken(t *testing.T) {
	for _, blank := range []string{"", "   ", "\t"} {
		_, err := runtime.NewGuest("https://acme.example.test", blank)
		misconfigured(t, err, "the guest token is empty")
	}
}

func TestAGuestClientRefusesABearerToken(t *testing.T) {
	_, err := runtime.NewGuest("https://acme.example.test", "guest-token", runtime.WithToken(token))

	misconfigured(t, err, "a guest client never carries a bearer token")
}

func TestAnEmptyBearerTokenIsRefusedRatherThanSent(t *testing.T) {
	for _, blank := range []string{"", "   ", "\t"} {
		_, err := runtime.New(baseURL, runtime.WithToken(blank))
		misconfigured(t, err, "the bearer token is empty: leave it out for a client with no token")
	}
}

func TestATokenThatWouldBreakTheHeaderIsRefused(t *testing.T) {
	for _, broken := range []string{"a\r\nX-Added: 1", "a\nb", "a\x00b", "a\x7fb"} {
		_, err := runtime.New(baseURL, runtime.WithToken(broken))
		misconfigured(t, err, "the bearer token holds a control character")

		_, err = runtime.NewGuest(baseURL, broken)
		misconfigured(t, err, "the guest token holds a control character")
	}
}

func TestTheBaseURLLosesItsTrailingSlash(t *testing.T) {
	for given, used := range map[string]string{
		"https://api.example.test":       "https://api.example.test",
		"https://api.example.test/":      "https://api.example.test",
		"https://api.example.test///":    "https://api.example.test",
		"  https://api.example.test/\n":  "https://api.example.test",
		"http://127.0.0.1:8000/":         "http://127.0.0.1:8000",
		"https://example.test/prefix/v2": "https://example.test/prefix/v2",
	} {
		client, err := runtime.New(given)
		noError(t, err)
		equal(t, client.BaseURL(), used)
	}
}

func TestABaseURLThatIsNotAnHTTPURLIsRefused(t *testing.T) {
	for _, given := range []string{
		"",
		"api.example.test",
		"/api",
		"ftp://api.example.test",
		"https://",
		"https:///api",
		"//api.example.test",
		"https://api.example.test:port",
		"https://api example.test",
	} {
		_, err := runtime.New(given)
		misconfigured(t, err, "the base URL is not a")
	}
}

func TestABaseURLWithAQueryOrAFragmentIsRefused(t *testing.T) {
	for _, given := range []string{
		"https://api.example.test?tenant=acme",
		"https://api.example.test/?",
		"https://api.example.test/#top",
		"https://api.example.test/#",
	} {
		_, err := runtime.New(given)
		misconfigured(t, err, "the base URL cannot carry a query string or a fragment")
	}
}

func TestABaseURLWithAUserNameOrAPasswordIsRefused(t *testing.T) {
	for _, given := range []string{
		"https://user@api.example.test",
		"https://user:hunter2@api.example.test",
		"https://:hunter2@api.example.test",
	} {
		_, err := runtime.New(given)
		misconfigured(t, err, "the base URL cannot carry a user name or a password")
	}
}

func TestABaseURLThatIsRefusedIsNotRepeated(t *testing.T) {
	for _, given := range append([]string{
		"https://user:hunter2@api.example.test",
		"ftp://user:hunter2@api.example.test",
		"https://user:hunter2@api.example.test:port",
		"https://api.example.test?token=hunter2",
		"https://api.example.test#hunter2",
	}, unparsed...) {
		_, err := runtime.New(given)
		if err == nil {
			t.Fatalf("%q was taken as a base URL", given)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("the error repeats what the base URL held: %v", err)
		}
	}
}

// unparsed is base URLs net/url does not parse, on Go 1.22 and on the newest Go alike. For the
// first seven its error quotes the port, which here is the hidden word whole. For the rest it
// quotes a piece of what it was given (the escape it could not read, a character of the host) or
// nothing of it.
var unparsed = []string{
	"https://api.example.test:hunter2",
	"https://api.example.test:hunter2/v1",
	"https://api.example.test:80:hunter2",
	"https://api.example.test:-hunter2",
	"https://user:pw@api.example.test:hunter2",
	"https://[::1]hunter2",
	"https://[::1]:hunter2",
	"https://[hunter2",
	"https://%hunter2",
	"https://api.example.test/%hunter2",
	"https://[fe80::1%hunter2]",
	"https://hunter2 api.example.test",
	"https://api.example.test/\thunter2",
	"https://us er:hunter2@api.example.test",
	":hunter2",
	"1hunter2://api.example.test",
}

func TestABaseURLTheParserRefusesIsNotQuoted(t *testing.T) {
	for _, given := range unparsed {
		_, err := runtime.New(given)

		held := failed(t, err, runtime.KindConfiguration)
		equal(t, held.Message, "the base URL is not a URL")
		equal(t, err.Error(), "splicewire: the client is set up wrongly: the base URL is not a URL")
		equal(t, held.Unwrap() == nil, true)
	}
}

// A host in brackets that is not an address is refused by the parser of a newer Go, which quotes
// it, and taken by the parser of Go 1.22. Where it is refused, it is not quoted either.
func TestABaseURLOnlyANewerGoRefusesIsNotQuoted(t *testing.T) {
	for _, given := range []string{"https://[hunter2]", "https://[hunter2]:443"} {
		_, err := runtime.New(given, runtime.WithHTTPClient(runtime.NewRecorder()))
		if err == nil {
			continue
		}

		held := failed(t, err, runtime.KindConfiguration)
		equal(t, held.Message, "the base URL is not a URL")
	}
}

func TestTheDefaultTimeoutsAreThePHPClients(t *testing.T) {
	equal(t, runtime.DefaultTimeout, 180*time.Second)
	equal(t, runtime.DefaultConnectTimeout, 10*time.Second)
}

func TestACallersHTTPClientKeepsItsOwnLimits(t *testing.T) {
	recorder := runtime.NewRecorder()
	limited := false
	watching := doerFunc(func(request *http.Request) (*http.Response, error) {
		_, limited = request.Context().Deadline()
		return recorder.Do(request)
	})

	untouched, err := runtime.New(baseURL, runtime.WithHTTPClient(watching))
	noError(t, err)
	send(t, untouched, get())
	equal(t, limited, false)

	withTimeout, err := runtime.New(baseURL, runtime.WithHTTPClient(watching), runtime.WithTimeout(time.Minute))
	noError(t, err)
	send(t, withTimeout, get())
	equal(t, limited, true)
}

func TestATimeoutOverACallersHTTPClientLimitsEachRequest(t *testing.T) {
	waiting := doerFunc(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})
	client, err := runtime.New(baseURL, runtime.WithHTTPClient(waiting), runtime.WithTimeout(20*time.Millisecond))
	noError(t, err)

	for range 2 {
		_, err = client.Do(context.Background(), get())

		held := failed(t, err, runtime.KindTransport)
		equal(t, errors.Is(err, context.DeadlineExceeded), true)
		equal(t, held.Response == nil, true)
	}
}

func TestATimeoutThatIsNotLongerThanNothingIsRefused(t *testing.T) {
	for _, limit := range []time.Duration{0, -time.Second} {
		_, err := runtime.New(baseURL, runtime.WithTimeout(limit))
		misconfigured(t, err, "the timeout has to be longer than nothing")

		_, err = runtime.New(baseURL, runtime.WithHTTPClient(runtime.NewRecorder()), runtime.WithTimeout(limit))
		misconfigured(t, err, "the timeout has to be longer than nothing")
	}
}

func TestAClientLimitsEachRequestThroughItsContext(t *testing.T) {
	standard, err := runtime.New(baseURL)
	noError(t, err)
	equal(t, standard.Limit(), runtime.DefaultTimeout)

	shorter, err := runtime.NewGuest(baseURL, "guest-token", runtime.WithTimeout(5*time.Second))
	noError(t, err)
	equal(t, shorter.Limit(), 5*time.Second)

	callers, err := runtime.New(baseURL, runtime.WithHTTPClient(runtime.NewRecorder()))
	noError(t, err)
	equal(t, callers.Limit(), time.Duration(0))

	both, err := runtime.New(baseURL, runtime.WithHTTPClient(runtime.NewRecorder()), runtime.WithTimeout(time.Minute))
	noError(t, err)
	equal(t, both.Limit(), time.Minute)
}

func TestTheDefaultClientBuildsWithAndWithoutATimeout(t *testing.T) {
	_, err := runtime.New(baseURL)
	noError(t, err)

	_, err = runtime.New(baseURL, runtime.WithToken(token), runtime.WithTimeout(5*time.Second))
	noError(t, err)

	_, err = runtime.NewGuest(baseURL, "guest-token", runtime.WithTimeout(5*time.Second))
	noError(t, err)

	_, err = runtime.New(baseURL, nil)
	noError(t, err)
}

func TestAClientDoesNotPrintItsToken(t *testing.T) {
	client, _ := bearer(t)
	guest, err := runtime.NewGuest(baseURL, "guest-secret", runtime.WithHTTPClient(runtime.NewRecorder()))
	noError(t, err)

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		for _, printed := range []string{
			fmt.Sprintf(verb, client),
			fmt.Sprintf(verb, *client),
			fmt.Sprintf(verb, guest),
			fmt.Sprintf(verb, *guest),
		} {
			for _, secret := range []string{token, "guest-secret", fmt.Sprintf("%x", token), fmt.Sprintf("%x", "guest-secret")} {
				if strings.Contains(printed, secret) {
					t.Fatalf("%s prints the token: %s", verb, printed)
				}
			}
		}
	}
	equal(t, client.String(), "splicewire client for https://api.example.test (bearer token)")
	equal(t, guest.String(), "splicewire client for https://api.example.test (guest token)")

	none, err := runtime.New(baseURL, runtime.WithHTTPClient(runtime.NewRecorder()))
	noError(t, err)
	equal(t, none.String(), "splicewire client for https://api.example.test (no token)")
}

func TestAClientAndItsCallsCanCrossGoroutines(t *testing.T) {
	client, recorder := bearer(t)
	shared := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	shared.File("file", runtime.File{Name: "a.txt", Content: []byte("hello")})

	var group sync.WaitGroup
	for index := range 32 {
		group.Add(2)
		go func() {
			defer group.Done()
			request := get()
			runtime.Query(request, "n", index)
			if _, err := client.Do(context.Background(), request); err != nil {
				t.Errorf("request %d: %v", index, err)
			}
		}()
		go func() {
			defer group.Done()
			if _, err := client.Do(context.Background(), shared); err != nil {
				t.Errorf("shared request %d: %v", index, err)
			}
		}()
	}
	group.Wait()

	equal(t, len(recorder.Requests()), 64)
}

func TestAContextThatIsCancelledIsATransportError(t *testing.T) {
	client, _ := bearer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := client.Do(ctx, get())

	failed(t, err, runtime.KindTransport)
	equal(t, errors.Is(err, context.Canceled), true)
	equal(t, err.Error(), "splicewire: the request did not complete: it was cancelled")
}

func TestAContextThatIsMissingIsAConfigurationError(t *testing.T) {
	client, recorder := bearer(t)

	//lint:ignore SA1012 the test passes no context on purpose
	_, err := client.Do(nil, get()) //nolint:staticcheck

	misconfigured(t, err, "the context is nil")
	equal(t, len(recorder.Requests()), 0)

	_, err = client.Do(context.Background(), nil)
	misconfigured(t, err, "there is no request to send")
}

func TestAClientNamesItselfInUserAgent(t *testing.T) {
	equal(t, runtime.UserAgent, "splicewire-go-connector/"+runtime.Version)
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(runtime.Version) {
		t.Fatalf("the version %q is not three numbers", runtime.Version)
	}

	bearerClient, bearerRecorder := bearer(t)
	guestRecorder := runtime.NewRecorder()
	guest, err := runtime.NewGuest(baseURL, "guest-token", runtime.WithHTTPClient(guestRecorder))
	noError(t, err)
	noneRecorder := runtime.NewRecorder()
	none, err := runtime.New(baseURL, runtime.WithHTTPClient(noneRecorder))
	noError(t, err)
	write := runtime.NewRequest(runtime.MethodPost, "/api/fragments").Member("title", "A title")

	for _, sending := range []struct {
		client   *runtime.Client
		recorder *runtime.Recorder
		request  *runtime.Request
	}{
		{bearerClient, bearerRecorder, get()},
		{bearerClient, bearerRecorder, write},
		{guest, guestRecorder, get()},
		{none, noneRecorder, get()},
	} {
		send(t, sending.client, sending.request)

		recorded := sent(t, sending.recorder)
		same(t, recorded.Request.Header.Values("User-Agent"), []string{"splicewire-go-connector/" + runtime.Version})
	}
}

func TestACallIsSentOnce(t *testing.T) {
	answer := func(status int, headers ...string) func(*runtime.Recorder) {
		return func(recorder *runtime.Recorder) {
			response := runtime.NewResponse(status, []byte("not now"))
			for index := 0; index+1 < len(headers); index += 2 {
				response.Headers.Set(headers[index], headers[index+1])
			}
			recorder.Answer(response)
		}
	}
	fail := func(cause error) func(*runtime.Recorder) {
		return func(recorder *runtime.Recorder) { recorder.Fail(cause) }
	}
	outcomes := []struct {
		name  string
		queue func(*runtime.Recorder)
		kind  runtime.Kind
	}{
		{"a request that did not complete", fail(errors.New("the line went dead")), runtime.KindTransport},
		{"a request that ran out of time", fail(context.DeadlineExceeded), runtime.KindTransport},
		{"a 408", answer(408), runtime.KindAPI},
		{"a 425", answer(425), runtime.KindAPI},
		{"a 429 that names a time to come back", answer(429, "Retry-After", "0"), runtime.KindAPI},
		{"a 500", answer(500), runtime.KindAPI},
		{"a 502", answer(502), runtime.KindAPI},
		{"a 503 that names a time to come back", answer(503, "Retry-After", "0"), runtime.KindAPI},
		{"a 504", answer(504), runtime.KindAPI},
	}
	requests := []struct {
		name  string
		build func() *runtime.Request
	}{
		{"a read", get},
		{"a write", func() *runtime.Request {
			return runtime.NewRequest(runtime.MethodPost, "/api/fragments").Member("title", "A title")
		}},
	}

	for _, outcome := range outcomes {
		for _, request := range requests {
			t.Run(outcome.name+" for "+request.name, func(t *testing.T) {
				client, recorder := bearer(t)
				outcome.queue(recorder)

				_, err := client.Do(context.Background(), request.build())

				failed(t, err, outcome.kind)
				equal(t, len(recorder.Requests()), 1)
			})
		}
	}

	t.Run("a request that outlives the client's limit", func(t *testing.T) {
		calls := 0
		waiting := doerFunc(func(request *http.Request) (*http.Response, error) {
			calls++
			<-request.Context().Done()
			return nil, request.Context().Err()
		})
		client, err := runtime.New(baseURL, runtime.WithHTTPClient(waiting), runtime.WithTimeout(20*time.Millisecond))
		noError(t, err)

		_, err = client.Do(context.Background(), get())

		failed(t, err, runtime.KindTransport)
		equal(t, errors.Is(err, context.DeadlineExceeded), true)
		equal(t, calls, 1)
	})
}
