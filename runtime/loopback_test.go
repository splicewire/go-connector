package runtime_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/splicewire/go-connector/runtime"
)

// arrived is one request as a listener on 127.0.0.1 read it.
type arrived struct {
	method           string
	target           string
	headers          http.Header
	body             []byte
	transferEncoding []string
	contentLength    int64
}

// listener is a server on 127.0.0.1 that keeps what arrives and answers with a handler.
func listener(t *testing.T, answer http.HandlerFunc) (*httptest.Server, func() arrived) {
	t.Helper()
	requests := make(chan arrived, 8)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		requests <- arrived{
			method:           request.Method,
			target:           request.RequestURI,
			headers:          request.Header.Clone(),
			body:             body,
			transferEncoding: request.TransferEncoding,
			contentLength:    request.ContentLength,
		}
		answer(writer, request)
	}))
	t.Cleanup(server.Close)
	return server, func() arrived {
		t.Helper()
		select {
		case request := <-requests:
			return request
		default:
			t.Fatalf("nothing arrived")
			return arrived{}
		}
	}
}

func TestTheDefaultTransportSendsAJSONRequestAndReadsTheResponse(t *testing.T) {
	server, last := listener(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("X-Request-Id", "r-1")
		writer.WriteHeader(201)
		_, _ = writer.Write([]byte(`{"data":{"id":"f1","title":"A title"}}`))
	})
	client, err := runtime.New(server.URL+"/", runtime.WithToken(token))
	noError(t, err)
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments/{parent}")
	runtime.PathArg(request, "parent", "a/b c")
	runtime.Query(request, "q", "a b+c")
	runtime.QueryList(request, "ids", []string{"x"})
	request.Member("title", "A title")

	response := send(t, client, request)

	equal(t, response.Status, 201)
	equal(t, response.Header("x-request-id"), "r-1")
	record, err := runtime.Data[fragment](response)
	noError(t, err)
	equal(t, record.ID, "f1")

	got := last()
	equal(t, got.method, "POST")
	equal(t, got.target, "/api/fragments/a%2Fb%20c?q=a%20b%2Bc&ids%5B0%5D=x")
	equal(t, got.headers.Get("Authorization"), "Bearer secret-token")
	equal(t, got.headers.Get("Accept"), "application/json")
	equal(t, got.headers.Get("Content-Type"), "application/json")
	equal(t, string(got.body), `{"title":"A title"}`)
	equal(t, got.contentLength, int64(len(`{"title":"A title"}`)))
}

func TestTheDefaultTransportSendsAMultipartBodyAsTheRequestEncodesIt(t *testing.T) {
	server, last := listener(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(204)
	})
	client, err := runtime.NewGuest(server.URL, "guest-token")
	noError(t, err)
	request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	request.File("file", runtime.File{Name: "a.bin", Content: []byte{0x00, 0xFF, '\r', '\n'}})
	runtime.Part(request, "title", "A title")
	runtime.PartList(request, "tags", []string{"a", "b"})

	response := send(t, client, request)

	equal(t, response.Status, 204)
	equal(t, len(response.Body), 0)
	got := last()
	equal(t, got.headers.Get("X-Guest-Token"), "guest-token")
	equal(t, got.headers.Get("Authorization"), "")
	equal(t, got.headers.Get("Content-Type"), request.ContentType())
	equal(t, string(got.body), string(request.Body()))

	mediaType, parameters, err := mime.ParseMediaType(got.headers.Get("Content-Type"))
	noError(t, err)
	equal(t, mediaType, "multipart/form-data")
	form, err := multipart.NewReader(bytesReader(got.body), parameters["boundary"]).ReadForm(1 << 20)
	noError(t, err)
	same(t, form.Value, map[string][]string{"title": {"A title"}, "tags": {"a", "b"}})
	equal(t, len(form.File["file"]), 1)
	equal(t, form.File["file"][0].Filename, "a.bin")
	equal(t, form.File["file"][0].Header.Get("Content-Type"), "application/octet-stream")
	opened, err := form.File["file"][0].Open()
	noError(t, err)
	content, err := io.ReadAll(opened)
	noError(t, err)
	same(t, content, []byte{0x00, 0xFF, '\r', '\n'})
}

func TestTheDefaultTransportSendsNoBodyAndNoContentTypeForABodylessRequest(t *testing.T) {
	for _, method := range []runtime.Method{runtime.MethodGet, runtime.MethodPost, runtime.MethodDelete} {
		server, last := listener(t, func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte("{}"))
		})
		client, err := runtime.New(server.URL)
		noError(t, err)

		send(t, client, runtime.NewRequest(method, "/api/fragments"))

		got := last()
		equal(t, got.method, string(method))
		equal(t, len(got.body), 0)
		equal(t, len(got.headers.Values("Content-Type")), 0)
		equal(t, len(got.transferEncoding), 0)
		equal(t, got.contentLength, int64(0))
		equal(t, len(got.headers.Values("Authorization")), 0)
		equal(t, len(got.headers.Values("X-Guest-Token")), 0)
	}
}

func TestTheDefaultTransportReturnsAnErrorStatusForTheClientToJudge(t *testing.T) {
	server, _ := listener(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Retry-After", "5")
		writer.WriteHeader(503)
		_, _ = writer.Write([]byte("down for a moment"))
	})
	client, err := runtime.New(server.URL)
	noError(t, err)

	_, err = client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindAPI)
	equal(t, held.Status(), 503)
	equal(t, held.Response.Header("retry-after"), "5")
	equal(t, held.Response.Text(), "down for a moment")
}

func TestTheDefaultClientDoesNotFollowARedirect(t *testing.T) {
	var followed atomic.Bool
	server, _ := listener(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/elsewhere" {
			followed.Store(true)
			return
		}
		writer.Header().Set("Location", "/api/elsewhere")
		writer.WriteHeader(302)
	})
	client, err := runtime.NewGuest(server.URL, "guest-token")
	noError(t, err)

	for _, method := range []runtime.Method{runtime.MethodGet, runtime.MethodPost} {
		_, err = client.Do(context.Background(), runtime.NewRequest(method, "/api/fragments"))

		held := failed(t, err, runtime.KindAPI)
		equal(t, held.Status(), 302)
		equal(t, held.Response.Header("location"), "/api/elsewhere")
	}
	equal(t, followed.Load(), false)
}

func TestARequestThatOutlivesItsTimeoutIsATransportError(t *testing.T) {
	release := make(chan struct{})
	server, _ := listener(t, func(_ http.ResponseWriter, request *http.Request) {
		select {
		case <-release:
		case <-request.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	client, err := runtime.New(server.URL, runtime.WithTimeout(50*time.Millisecond))
	noError(t, err)

	started := time.Now()
	_, err = client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindTransport)
	equal(t, held.Response == nil, true)
	equal(t, errors.Is(err, context.DeadlineExceeded), true)
	equal(t, err.Error(), "splicewire: the request did not complete: it timed out")
	if waited := time.Since(started); waited > 10*time.Second {
		t.Fatalf("the request waited %s", waited)
	}
}

func TestAContextThatRunsOutOfTimeEndsTheRequest(t *testing.T) {
	release := make(chan struct{})
	server, _ := listener(t, func(_ http.ResponseWriter, request *http.Request) {
		select {
		case <-release:
		case <-request.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	client, err := runtime.New(server.URL)
	noError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err = client.Do(ctx, get())

	failed(t, err, runtime.KindTransport)
	equal(t, errors.Is(err, context.DeadlineExceeded), true)
	equal(t, err.Error(), "splicewire: the request did not complete: it timed out")
}

func TestAHostThatRefusesTheConnectionIsATransportError(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	noError(t, err)
	address := closed.Addr().String()
	noError(t, closed.Close())
	client, err := runtime.New("http://"+address, runtime.WithTimeout(5*time.Second))
	noError(t, err)

	_, err = client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindTransport)
	equal(t, held.Cause != nil, true)
	equal(t, held.Response == nil, true)
	var dialled *net.OpError
	equal(t, errors.As(err, &dialled), true)
	equal(t, dialled.Op, "dial")
	equal(t, err.Error(), "splicewire: the request did not complete: the connection was not made")
}

// roundTripperFunc is a function as a transport.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// swapped puts another transport in place of net/http's default one for a test, and puts the old
// one back when the test ends. A test that calls it cannot run beside another one; no test of
// this package is parallel, and one that swaps the default must not become so.
func swapped(t *testing.T, instead http.RoundTripper) {
	t.Helper()
	before := http.DefaultTransport
	http.DefaultTransport = instead
	t.Cleanup(func() { http.DefaultTransport = before })
}

func TestTheClientsTransportIsItsOwnWithEverySettingWritten(t *testing.T) {
	client, err := runtime.New(baseURL)
	noError(t, err)

	transport := client.Transport()

	equal(t, transport != nil, true)
	equal(t, http.RoundTripper(transport) == http.DefaultTransport, false)
	equal(t, transport.TLSClientConfig == nil, true)
	equal(t, transport.Proxy != nil, true)
	equal(t, transport.DialContext != nil, true)
	equal(t, transport.ForceAttemptHTTP2, true)
	equal(t, transport.MaxIdleConns, 100)
	equal(t, transport.IdleConnTimeout, 90*time.Second)
	equal(t, transport.TLSHandshakeTimeout, 10*time.Second)
	equal(t, transport.ExpectContinueTimeout, time.Second)

	other, err := runtime.New(baseURL)
	noError(t, err)
	equal(t, other.Transport() == transport, false)

	own, err := runtime.New(baseURL, runtime.WithHTTPClient(runtime.NewRecorder()))
	noError(t, err)
	equal(t, own.Transport() == nil, true)
}

func TestAClientIsBuiltWhateverTheDefaultTransportIs(t *testing.T) {
	var asked atomic.Int32
	swapped(t, roundTripperFunc(func(*http.Request) (*http.Response, error) {
		asked.Add(1)
		return nil, errors.New("the default transport was asked")
	}))
	server, last := listener(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(204)
	})

	client, err := runtime.New(server.URL)
	noError(t, err)
	response := send(t, client, get())

	equal(t, response.Status, 204)
	equal(t, last().target, "/api/fragments")
	equal(t, asked.Load(), int32(0))
}

func TestTheClientVerifiesTLSWhateverTheDefaultTransportSkips(t *testing.T) {
	var reached atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached.Add(1)
	}))
	// The server writes a line for each handshake a client gives up on. The test expects one.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)

	// The program told net/http's default transport to trust any certificate. The server's is
	// signed by an authority no system trusts.
	skipping := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	t.Cleanup(skipping.CloseIdleConnections)
	swapped(t, skipping)

	// The control: through that transport the handler is reached, so a call that does not reach
	// it was stopped by the check and by nothing else.
	answer, err := (&http.Client{Transport: http.DefaultTransport}).Get(server.URL)
	noError(t, err)
	noError(t, answer.Body.Close())
	equal(t, reached.Load(), int32(1))

	client, err := runtime.New(server.URL, runtime.WithToken(token), runtime.WithTimeout(10*time.Second))
	noError(t, err)
	_, err = client.Do(context.Background(), get())

	held := failed(t, err, runtime.KindTransport)
	var unverified *tls.CertificateVerificationError
	equal(t, errors.As(err, &unverified), true)
	equal(t, held.Response == nil, true)
	equal(t, reached.Load(), int32(1))
	equal(t, err.Error(), "splicewire: the request did not complete")
}

func TestTheDefaultTransportSendsTheClientsNameAndNoOther(t *testing.T) {
	server, last := listener(t, func(http.ResponseWriter, *http.Request) {})
	client, err := runtime.New(server.URL)
	noError(t, err)

	send(t, client, get())

	same(t, last().headers.Values("User-Agent"), []string{"splicewire-go-connector/" + runtime.Version})
}

// knock is one request a server read: its method and the address it came from, which is the same
// for two requests on one connection.
type knock struct {
	method string
	from   string
}

// hangsUp is a server on 127.0.0.1 that answers the first request it reads. For each one after
// it, it reads the whole request and closes the connection without a byte of an answer.
func hangsUp(t *testing.T) (*httptest.Server, func() []knock) {
	t.Helper()
	var lock sync.Mutex
	var knocks []knock
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		lock.Lock()
		knocks = append(knocks, knock{method: request.Method, from: request.RemoteAddr})
		first := len(knocks) == 1
		lock.Unlock()
		if first {
			return
		}
		hijacker, ok := writer.(http.Hijacker)
		if !ok {
			t.Errorf("the server cannot close a connection itself")
			return
		}
		connection, _, err := hijacker.Hijack()
		if err != nil {
			t.Errorf("the server could not take the connection: %v", err)
			return
		}
		_ = connection.Close()
	}))
	t.Cleanup(server.Close)
	return server, func() []knock {
		lock.Lock()
		defer lock.Unlock()
		return append([]knock(nil), knocks...)
	}
}

func TestAWriteTheServerReadAndDidNotAnswerIsNotWrittenAgain(t *testing.T) {
	for _, method := range []runtime.Method{
		runtime.MethodPost, runtime.MethodPut, runtime.MethodPatch, runtime.MethodDelete,
	} {
		t.Run(string(method), func(t *testing.T) {
			server, knocks := hangsUp(t)
			client, err := runtime.New(server.URL, runtime.WithTimeout(5*time.Second))
			noError(t, err)
			send(t, client, get())
			request := runtime.NewRequest(method, "/api/fragments/f1")
			if method != runtime.MethodDelete {
				request.Member("title", "A title")
			}

			_, err = client.Do(context.Background(), request)

			failed(t, err, runtime.KindTransport)
			got := knocks()
			if len(got) != 2 {
				t.Fatalf("the server read %d requests and 2 were sent: %v", len(got), got)
			}
			equal(t, got[1].method, string(method))
			if got[1].from != got[0].from {
				t.Fatalf("the write went on a new connection, so this says nothing of one that is reused")
			}
		})
	}
}

// The control for the test above, and the contract's own words (section 7, "A call is sent
// once"): net/http does write a GET again when a connection it reused closes before a byte of an
// answer, so the server above shows a second write when there is one. If this stops holding, the
// test above can no longer tell, and the contract's sentence about net/http is to be read again.
func TestNetHTTPWritesAGetAgainWhenAReusedConnectionCloses(t *testing.T) {
	server, knocks := hangsUp(t)
	client, err := runtime.New(server.URL, runtime.WithTimeout(5*time.Second))
	noError(t, err)
	send(t, client, get())

	_, err = client.Do(context.Background(), get())

	failed(t, err, runtime.KindTransport)
	got := knocks()
	if len(got) != 3 {
		t.Fatalf("the server read %d requests: one answered, one it hung up on, and net/http's second write: %v", len(got), got)
	}
	equal(t, got[1].from, got[0].from)
	if got[2].from == got[0].from {
		t.Fatalf("the second write went on the connection that had closed")
	}
}
