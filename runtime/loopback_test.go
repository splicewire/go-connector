package runtime_test

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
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
}
