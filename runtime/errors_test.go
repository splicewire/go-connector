package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/splicewire/go-connector/runtime"
)

// conflict is a refusal component that is an error itself, as a generated one is.
type conflict struct {
	Code   string  `json:"code"`
	Detail *string `json:"detail"`
}

func (c *conflict) Error() string {
	return "conflict: " + c.Code
}

// invalid is a refusal component that is not an error.
type invalid struct {
	Message string              `json:"message"`
	Errors  map[string][]string `json:"errors"`
}

// guarded is a request that declares both refusals.
func guarded() *runtime.Request {
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.Refusal(runtime.RefusalOf[conflict](409, "code", "detail"))
	request.Refusal(runtime.RefusalOf[invalid](422, "message", "errors"))
	return request
}

func TestAResponseOutside200To299IsAnAPIErrorWithTheResponse(t *testing.T) {
	client, recorder := bearer(t)
	answer := runtime.NewResponse(404, []byte(`{"message":"No fragment."}`))
	answer.Headers.Set("X-Request-Id", "r-1")
	recorder.Answer(answer)

	_, err := client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindAPI)
	equal(t, held.Status(), 404)
	equal(t, held.Response.Status, 404)
	equal(t, held.Response.Header("x-request-id"), "r-1")
	equal(t, held.Response.Text(), `{"message":"No fragment."}`)
	equal(t, held.Refusal == nil, true)
	equal(t, err.Error(), "splicewire: the API answered 404")
}

func TestARedirectOrAServerErrorIsAnAPIErrorToo(t *testing.T) {
	for _, status := range []int{199, 300, 302, 304, 400, 401, 403, 429, 500, 503} {
		err := refused(t, get(), status, "")

		held := failed(t, err, runtime.KindAPI)
		equal(t, held.Status(), status)
	}
}

func TestADeclaredRefusalDecodesToItsComponent(t *testing.T) {
	err := refused(t, guarded(), 409, `{"code":"stale","detail":"It changed.","extra":true}`)

	held := failed(t, err, runtime.KindRefusal)
	equal(t, held.Status(), 409)
	equal(t, held.Response.Text(), `{"code":"stale","detail":"It changed.","extra":true}`)
	equal(t, err.Error(), "splicewire: the request was refused (409)")

	component, ok := runtime.AsRefusal[conflict](err)
	equal(t, ok, true)
	equal(t, component.Code, "stale")
	equal(t, *component.Detail, "It changed.")

	var reached *conflict
	equal(t, errors.As(err, &reached), true)
	equal(t, reached, component)

	_, ok = runtime.AsRefusal[invalid](err)
	equal(t, ok, false)
}

func TestEachDeclaredStatusHasItsOwnRefusal(t *testing.T) {
	err := refused(t, guarded(), 422, `{"message":"No.","errors":{"title":["Required."]}}`)

	failed(t, err, runtime.KindRefusal)
	component, ok := runtime.AsRefusal[invalid](err)
	equal(t, ok, true)
	equal(t, component.Message, "No.")
	same(t, component.Errors, map[string][]string{"title": {"Required."}})

	var other *conflict
	equal(t, errors.As(err, &other), false)
}

func TestTheFirstRefusalThatMatchesIsTheOneReturned(t *testing.T) {
	type narrow struct {
		Code  string `json:"code"`
		Stage string `json:"stage"`
	}
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.Refusal(runtime.RefusalOf[narrow](409, "code", "stage"))
	request.Refusal(runtime.RefusalOf[conflict](409, "code"))

	_, ok := runtime.AsRefusal[narrow](refused(t, request, 409, `{"code":"stale","stage":"draft"}`))
	equal(t, ok, true)

	_, ok = runtime.AsRefusal[conflict](refused(t, request, 409, `{"code":"stale"}`))
	equal(t, ok, true)
}

func TestARequiredMemberThatIsNullStillCountsAsHeld(t *testing.T) {
	err := refused(t, guarded(), 409, `{"code":"stale","detail":null}`)

	failed(t, err, runtime.KindRefusal)
	component, ok := runtime.AsRefusal[conflict](err)
	equal(t, ok, true)
	equal(t, component.Code, "stale")
	equal(t, component.Detail == nil, true)
}

func TestABodyWithoutEveryRequiredMemberIsAnAPIError(t *testing.T) {
	err := refused(t, guarded(), 409, `{"code":"stale"}`)

	held := failed(t, err, runtime.KindAPI)
	equal(t, held.Status(), 409)
	equal(t, held.Response.Text(), `{"code":"stale"}`)
	_, ok := runtime.AsRefusal[conflict](err)
	equal(t, ok, false)
}

func TestABodyThatDoesNotDecodeToTheComponentIsAnAPIError(t *testing.T) {
	err := refused(t, guarded(), 409, `{"code":5,"detail":"It changed."}`)

	failed(t, err, runtime.KindAPI)
}

func TestABodyThatIsNotAJSONObjectIsAnAPIError(t *testing.T) {
	for _, body := range []string{"", "Conflict", `["code","detail"]`, `"code"`, "null", `{"code":`} {
		err := refused(t, guarded(), 409, body)

		held := failed(t, err, runtime.KindAPI)
		equal(t, held.Response.Text(), body)
	}
}

func TestAnUndeclaredStatusIsAnAPIErrorWhateverTheBodyHolds(t *testing.T) {
	err := refused(t, guarded(), 410, `{"code":"stale","detail":"It changed.","message":"No.","errors":{}}`)

	held := failed(t, err, runtime.KindAPI)
	equal(t, held.Status(), 410)
}

func TestARequestThatDidNotCompleteIsATransportErrorWithItsCause(t *testing.T) {
	client, recorder := bearer(t)
	cause := errors.New("the line went dead")
	recorder.Fail(cause)

	_, err := client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindTransport)
	equal(t, held.Cause, cause)
	equal(t, errors.Is(err, cause), true)
	equal(t, held.Response == nil, true)
	equal(t, held.Status(), 0)
	equal(t, errors.Unwrap(err), cause)
	equal(t, err.Error(), "splicewire: the request did not complete")
}

func TestAnHTTPClientThatReturnsNothingIsATransportError(t *testing.T) {
	nothing := doerFunc(func(*http.Request) (*http.Response, error) { return nil, nil })
	client, err := runtime.New(baseURL, runtime.WithHTTPClient(nothing))
	noError(t, err)

	_, err = client.Do(context.Background(), get())

	failed(t, err, runtime.KindTransport)
}

func TestTheRecorderAnswersInOrderThenWithAnEmptyObject(t *testing.T) {
	client, recorder := bearer(t)
	recorder.
		Answer(runtime.JSONResponse(201, map[string]any{"data": map[string]any{"id": "f1"}})).
		Fail(errors.New("down")).
		Answer(runtime.NewResponse(204, nil))

	first := send(t, client, get())
	equal(t, first.Status, 201)
	equal(t, first.Header("content-type"), "application/json")
	equal(t, first.Text(), `{"data":{"id":"f1"}}`)

	_, err := client.Do(context.Background(), get())
	failed(t, err, runtime.KindTransport)

	third := send(t, client, get())
	equal(t, third.Status, 204)
	equal(t, len(third.Body), 0)

	for range 2 {
		after := send(t, client, get())
		equal(t, after.Status, 200)
		equal(t, after.Text(), "{}")
		equal(t, after.Header("content-type"), "application/json")
	}
	equal(t, len(recorder.Requests()), 5)
}

func TestARecorderWithNoRequestHasNoLastOne(t *testing.T) {
	recorder := runtime.NewRecorder()

	_, ok := recorder.Last()

	equal(t, ok, false)
	equal(t, len(recorder.Requests()), 0)
}

func TestAConfigurationErrorSaysWhatIsWrong(t *testing.T) {
	_, err := runtime.New("api.example.test")

	held := failed(t, err, runtime.KindConfiguration)
	equal(t, held.Message, "the base URL is not an http or https URL")
	equal(t, err.Error(), "splicewire: the client is set up wrongly: the base URL is not an http or https URL")
	equal(t, held.Status(), 0)
	equal(t, held.Response == nil, true)
	equal(t, held.Unwrap() == nil, true)
}

func TestARefusalCanBeReadBack(t *testing.T) {
	refusal := runtime.RefusalOf[conflict](409, "code", "detail")

	equal(t, refusal.Status(), 409)
	same(t, refusal.Required(), []string{"code", "detail"})
	equal(t, refusal.String(), "refusal 409 as runtime_test.conflict requiring [code detail]")

	equal(t, runtime.RefusalOf[invalid](422).Status(), 422)
	equal(t, len(runtime.RefusalOf[invalid](422).Required()), 0)
}

func TestARefusalThatWasNotDeclaredIsAConfigurationError(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.Refusal(runtime.Refusal{})

	misconfigured(t, request.Err(), "a refusal is declared with RefusalOf")
}

func TestAnErrorIsReachedThroughWhateverWrapsIt(t *testing.T) {
	wrapped := fmt.Errorf("creating the fragment: %w", refused(t, guarded(), 409, `{"code":"stale","detail":null}`))

	failed(t, wrapped, runtime.KindRefusal)
	component, ok := runtime.AsRefusal[conflict](wrapped)
	equal(t, ok, true)
	equal(t, component.Code, "stale")
	var reached *conflict
	equal(t, errors.As(wrapped, &reached), true)

	_, ok = runtime.AsRefusal[conflict](errors.New("something else"))
	equal(t, ok, false)
	_, ok = runtime.AsRefusal[conflict](nil)
	equal(t, ok, false)
}

// The errors that come from a response. logged_test.go holds the same rule for the other kinds.
func TestAnErrorNeverHoldsTheTokenOrTheBody(t *testing.T) {
	body := `{"code":"stale","detail":"` + hidden + `","message":"private words","errors":{}}`
	for _, err := range []error{
		refused(t, get(), 500, body),
		refused(t, get(), 401, hidden),
		refused(t, guarded(), 409, body),
		refused(t, guarded(), 422, body),
	} {
		silent(t, err, hidden, "private words", "stale", token)
	}
}

func TestEveryKindHasAName(t *testing.T) {
	for kind, name := range map[runtime.Kind]string{
		runtime.KindConfiguration: "configuration",
		runtime.KindTransport:     "transport",
		runtime.KindAPI:           "API",
		runtime.KindRefusal:       "refusal",
		runtime.KindDecode:        "decode",
		runtime.Kind(0):           "unknown",
	} {
		equal(t, kind.String(), name)
	}
	equal(t, (&runtime.Error{}).Error(), "splicewire: an error of no kind")
}

// broken is a body that fails when it is read.
type broken struct{ cause error }

func (b broken) Read([]byte) (int, error) { return 0, b.cause }
func (b broken) Close() error             { return nil }

func TestAResponseThatCannotBeReadToItsEndIsATransportError(t *testing.T) {
	cause := errors.New("the line went dead half way")
	half := doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: broken{cause}}, nil
	})
	client, err := runtime.New(baseURL, runtime.WithHTTPClient(half))
	noError(t, err)

	_, err = client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindTransport)
	equal(t, held.Cause, cause)
	equal(t, held.Response == nil, true)
}

func TestAnHTTPClientsResponseWithNoHeadersAndNoBodyIsRead(t *testing.T) {
	bare := doerFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204}, nil
	})
	client, err := runtime.New(baseURL, runtime.WithHTTPClient(bare))
	noError(t, err)

	response := send(t, client, get())

	equal(t, response.Status, 204)
	equal(t, len(response.Body), 0)
	equal(t, response.Header("content-type"), "")
	equal(t, response.Headers != nil, true)
}

func TestARequestThatCannotBeWrittenAsAURLIsAConfigurationError(t *testing.T) {
	client, recorder := bearer(t)

	_, err := client.Do(context.Background(), runtime.NewRequest(runtime.MethodGet, "/api/frag\nments"))

	misconfigured(t, err, "the request could not be built")
	equal(t, len(recorder.Requests()), 0)
}

func TestTheRecorderTakesARequestFromAnyCaller(t *testing.T) {
	recorder := runtime.NewRecorder().Answer(&runtime.Response{Status: 202})
	plain, err := http.NewRequest("GET", "https://api.example.test/api/fragments", nil)
	noError(t, err)

	answer, err := recorder.Do(plain)

	noError(t, err)
	equal(t, answer.StatusCode, 202)
	equal(t, answer.Header != nil, true)
	kept := sent(t, recorder)
	equal(t, len(kept.Query()), 0)
	equal(t, len(kept.Body), 0)

	odd, err := http.NewRequest("GET", "https://api.example.test/api/fragments", nil)
	noError(t, err)
	odd.URL.RawQuery = "q=%zz&flag"
	_, err = recorder.Do(odd)
	noError(t, err)
	same(t, sent(t, recorder).Query(), []runtime.Pair{{Name: "q", Value: "%zz"}, {Name: "flag", Value: ""}})

	cause := errors.New("the body ran dry")
	unreadable, err := http.NewRequest("POST", "https://api.example.test/api/fragments", broken{cause})
	noError(t, err)
	_, err = recorder.Do(unreadable)
	equal(t, err, cause)
	equal(t, len(recorder.Requests()), 2)
}
