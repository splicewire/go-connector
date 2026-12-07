package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	for _, given := range []string{
		"https://user:hunter2@api.example.test",
		"ftp://user:hunter2@api.example.test",
		"https://user:hunter2@api.example.test:port",
		"https://api.example.test?token=hunter2",
		"https://api.example.test#hunter2",
	} {
		_, err := runtime.New(given)
		if err == nil {
			t.Fatalf("%q was taken as a base URL", given)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("the error repeats what the base URL held: %v", err)
		}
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
