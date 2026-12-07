package runtime_test

import (
	"math"
	"strings"
	"testing"

	"github.com/splicewire/go-connector/runtime"
)

type fragmentKind string

type priority int64

// marked writes its own JSON through [runtime.Encode], as a generated record with a list does.
type marked struct {
	Note string   `json:"note"`
	Tags []string `json:"tags"`
}

func (m marked) MarshalJSON() ([]byte, error) {
	type record marked
	if m.Tags == nil {
		m.Tags = []string{}
	}
	return runtime.Encode(record(m))
}

func TestTheURLIsTheBaseURLThenThePath(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodGet, "api/fragments")
	runtime.Query(request, "page", int64(2))

	send(t, client, request)

	equal(t, client.BaseURL(), "https://api.example.test")
	equal(t, request.Path(), "/api/fragments")
	equal(t, sent(t, recorder).URL(), "https://api.example.test/api/fragments?page=2")
}

func TestABaseURLWithAPathKeepsIt(t *testing.T) {
	recorder := runtime.NewRecorder()
	client, err := runtime.New("https://example.test/v2/", runtime.WithHTTPClient(recorder))
	noError(t, err)

	send(t, client, get())

	equal(t, sent(t, recorder).URL(), "https://example.test/v2/api/fragments")
}

func TestEveryMethodHasItsWireName(t *testing.T) {
	for method, name := range map[runtime.Method]string{
		runtime.MethodGet:    "GET",
		runtime.MethodPost:   "POST",
		runtime.MethodPut:    "PUT",
		runtime.MethodPatch:  "PATCH",
		runtime.MethodDelete: "DELETE",
	} {
		client, recorder := bearer(t)
		request := runtime.NewRequest(method, "/api/fragments")

		send(t, client, request)

		equal(t, string(request.Method()), name)
		equal(t, sent(t, recorder).Method(), name)
	}
}

func TestAPathArgumentIsOnePercentEncodedSegment(t *testing.T) {
	for written, encoded := range map[string]string{
		"plain-id_1.~":  "plain-id_1.~",
		"a/b":           "a%2Fb",
		"a b":           "a%20b",
		"a?b#c":         "a%3Fb%23c",
		"100%+1":        "100%25%2B1",
		"é":             "%C3%A9",
		"a:b@c;d=e,f&g": "a%3Ab%40c%3Bd%3De%2Cf%26g",
		"...":           "...",
	} {
		segment, err := runtime.PathSegment(written)
		noError(t, err)
		equal(t, segment, encoded)
	}

	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodGet, "/api/fragments/{fragment}")
	runtime.PathArg(request, "fragment", "a/b c")
	send(t, client, request)
	equal(t, sent(t, recorder).Path(), "/api/fragments/a%2Fb%20c")
}

func TestAPathArgumentThatIsNotOneSegmentIsRefused(t *testing.T) {
	for _, written := range []string{"", ".", ".."} {
		_, err := runtime.PathSegment(written)
		misconfigured(t, err, "it would not be sent as one path segment")
	}
}

func TestScalarsHaveOneWireSpelling(t *testing.T) {
	request := get()
	runtime.Query(request, "string", "as written")
	runtime.Query(request, "whole", int64(-7))
	runtime.Query(request, "int", 3)
	runtime.Query(request, "yes", true)
	runtime.Query(request, "no", false)
	runtime.Query(request, "one", 1.0)
	runtime.Query(request, "half", 0.5)
	runtime.Query(request, "tiny", 1e-7)
	runtime.Query(request, "huge", 1e21)
	runtime.Query(request, "third", 1.0/3.0)
	runtime.Query(request, "kind", fragmentKind("note"))
	runtime.Query(request, "priority", priority(2))
	runtime.Query(request, "largest", int64(math.MaxInt64))

	same(t, request.Query(), []runtime.Pair{
		{Name: "string", Value: "as written"},
		{Name: "whole", Value: "-7"},
		{Name: "int", Value: "3"},
		{Name: "yes", Value: "1"},
		{Name: "no", Value: "0"},
		{Name: "one", Value: "1"},
		{Name: "half", Value: "0.5"},
		{Name: "tiny", Value: "0.0000001"},
		{Name: "huge", Value: "1000000000000000000000"},
		{Name: "third", Value: "0.3333333333333333"},
		{Name: "kind", Value: "note"},
		{Name: "priority", Value: "2"},
		{Name: "largest", Value: "9223372036854775807"},
	})
}

func TestQueryArgumentsAreSentInTheirWireSpelling(t *testing.T) {
	client, recorder := bearer(t)
	request := get()
	runtime.Query(request, "q", "a b+c&d=e")
	runtime.Query(request, "page", int64(2))
	runtime.Query(request, "archived", false)
	runtime.Query(request, "é", "ü")

	send(t, client, request)

	equal(t, request.RawQuery(), "q=a%20b%2Bc%26d%3De&page=2&archived=0&%C3%A9=%C3%BC")
	recorded := sent(t, recorder)
	equal(t, recorded.Request.URL.RawQuery, request.RawQuery())
	same(t, recorded.Query(), []runtime.Pair{
		{Name: "q", Value: "a b+c&d=e"},
		{Name: "page", Value: "2"},
		{Name: "archived", Value: "0"},
		{Name: "é", Value: "ü"},
	})
}

func TestAnUnsetQueryArgumentIsNotSent(t *testing.T) {
	request := get()
	runtime.QueryOpt(request, "q", (*string)(nil))
	runtime.QueryOpt(request, "page", ptr(int64(3)))
	runtime.QueryOpt(request, "archived", (*bool)(nil))

	same(t, request.Query(), []runtime.Pair{{Name: "page", Value: "3"}})
}

func TestAListIsSentWithAnIndexPerElement(t *testing.T) {
	client, recorder := bearer(t)
	request := get()
	runtime.QueryList(request, "ids", []string{"a", "b"})
	runtime.QueryList(request, "sizes", []int64{10, 20})

	send(t, client, request)

	equal(t, request.RawQuery(), "ids%5B0%5D=a&ids%5B1%5D=b&sizes%5B0%5D=10&sizes%5B1%5D=20")
	same(t, sent(t, recorder).Query(), []runtime.Pair{
		{Name: "ids[0]", Value: "a"},
		{Name: "ids[1]", Value: "b"},
		{Name: "sizes[0]", Value: "10"},
		{Name: "sizes[1]", Value: "20"},
	})
}

func TestAFamilyIsSentAsPrefixKeyValue(t *testing.T) {
	request := get()
	request.QueryFamily("filter", map[string]string{"status": "open", "kind": "note", "author": "me"})

	same(t, request.Query(), []runtime.Pair{
		{Name: "filter[author]", Value: "me"},
		{Name: "filter[kind]", Value: "note"},
		{Name: "filter[status]", Value: "open"},
	})
}

func TestARequestWithNoBodySendsNoBodyAndNoContentType(t *testing.T) {
	for _, method := range []runtime.Method{runtime.MethodGet, runtime.MethodPost, runtime.MethodDelete} {
		client, recorder := bearer(t)
		request := runtime.NewRequest(method, "/api/fragments")

		send(t, client, request)

		recorded := sent(t, recorder)
		equal(t, request.ContentType(), "")
		equal(t, len(request.Body()), 0)
		equal(t, recorded.HasHeader("content-type"), false)
		equal(t, len(recorded.Body), 0)
		equal(t, recorded.Request.ContentLength, int64(0))
	}
}

func TestAJSONBodyHoldsEveryMemberItWasGiven(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.Member("title", "A title")
	request.Member("position", int64(3))
	request.Member("public", true)
	request.Member("weight", 0.5)
	request.Member("note", (*string)(nil))
	request.Member("tags", []string{"a", "b"})
	request.Member("title", "The last title")

	send(t, client, request)

	recorded := sent(t, recorder)
	equal(t, recorded.Header("content-type"), "application/json")
	equal(t, string(recorded.Body), string(request.Body()))
	sameJSON(t, recorded.Body, `{"title":"The last title","position":3,"public":true,"weight":0.5,"note":null,"tags":["a","b"]}`)
}

func TestACollapsedBodyIsSentAsGiven(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodPut, "/api/settings")
	request.Payload([]map[string]any{{"id": "a"}, {"id": "b"}})

	send(t, client, request)

	recorded := sent(t, recorder)
	equal(t, recorded.Header("content-type"), "application/json")
	equal(t, string(recorded.Body), `[{"id":"a"},{"id":"b"}]`)
}

func TestAnArgumentBecomesAJSONMember(t *testing.T) {
	type position struct {
		Line   int64   `json:"line"`
		Column *int64  `json:"column,omitempty"`
		Label  *string `json:"label,omitempty"`
	}
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.Member("at", position{Line: 4, Label: ptr("<a & b>")})
	request.Member("kind", fragmentKind("note"))
	request.Member("priority", priority(2))
	request.Member("anything", map[string]any{"deep": []any{1, "two", nil}})

	noError(t, request.Err())
	equal(t, string(request.Body()),
		`{"anything":{"deep":[1,"two",null]},"at":{"line":4,"label":"<a & b>"},"kind":"note","priority":2}`)
}

func TestAValueIsEncodedAsABodyHoldsIt(t *testing.T) {
	written, err := runtime.Encode(map[string]any{"note": "<a href=\"x\">&</a>", "tags": []string{}})
	noError(t, err)
	equal(t, string(written), `{"note":"<a href=\"x\">&</a>","tags":[]}`)

	// A record that writes its own JSON is the same bytes inside a body as on its own.
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments").Member("first", marked{Note: "<b>&"})
	noError(t, request.Err())
	equal(t, string(request.Body()), `{"first":{"note":"<b>&","tags":[]}}`)

	_, err = runtime.Encode(math.Inf(1))
	misconfigured(t, err, "could not be written as JSON")
}

func TestAnArgumentThatIsNotJSONIsAConfigurationError(t *testing.T) {
	for name, value := range map[string]any{
		"not a number": math.NaN(),
		"infinity":     math.Inf(1),
		"a channel":    make(chan int),
		"a function":   func() {},
	} {
		member := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
		member.Member("value", value)
		if member.Err() == nil {
			t.Fatalf("%s was written as a member", name)
		}
		misconfigured(t, member.Err(), "an argument could not be written as JSON")

		payload := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
		payload.Payload(value)
		misconfigured(t, payload.Err(), "an argument could not be written as JSON")
	}
}

func TestAMultipartBodyIsOnePartPerValue(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	request.File("file", runtime.File{Name: "a.txt", Content: []byte("hello\r\nworld"), ContentType: "text/plain"})
	runtime.Part(request, "title", "A title")
	runtime.Part(request, "public", true)
	runtime.PartList(request, "tags", []string{"a", "b"})

	send(t, client, request)

	recorded := sent(t, recorder)
	equal(t, recorded.Header("content-type"), "multipart/form-data; boundary=splicewire-boundary-0000")
	equal(t, string(recorded.Body), strings.Join([]string{
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="file"; filename="a.txt"`,
		"Content-Type: text/plain",
		"",
		"hello\r\nworld",
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="title"`,
		"",
		"A title",
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="public"`,
		"",
		"1",
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="tags"`,
		"",
		"a",
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="tags"`,
		"",
		"b",
		"--splicewire-boundary-0000--",
		"",
	}, "\r\n"))
}

func TestAFileWithNoMediaTypeIsSentAsBytes(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	request.File("file", runtime.File{Name: "", Content: []byte{0x00, 0xFF}})

	same(t, request.Parts(), []runtime.BodyPart{
		{Name: "file", FileName: "", ContentType: "application/octet-stream", Content: []byte{0x00, 0xFF}},
	})
	equal(t, string(request.Body()), strings.Join([]string{
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="file"; filename=""`,
		"Content-Type: application/octet-stream",
		"",
		"\x00\xFF",
		"--splicewire-boundary-0000--",
		"",
	}, "\r\n"))
}

func TestTheBoundaryOccursInNoPart(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	request.File("file", runtime.File{Name: "splicewire-boundary-0001.txt", Content: []byte("--splicewire-boundary-0000--")})
	runtime.Part(request, "splicewire-boundary-0002", "x")

	equal(t, request.ContentType(), "multipart/form-data; boundary=splicewire-boundary-0003")
	// Two parts: the boundary opens each and closes the body.
	equal(t, strings.Count(string(request.Body()), "splicewire-boundary-0003"), 3)
}

func TestAPartNameCannotEndItsOwnHeader(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	request.File("a\"b\r\nc", runtime.File{
		Name:        "d\"e\r\nf.txt",
		Content:     []byte("x"),
		ContentType: "text/plain\r\nX-Added: 1",
	})

	equal(t, string(request.Body()), strings.Join([]string{
		"--splicewire-boundary-0000",
		`Content-Disposition: form-data; name="a%22b%0D%0Ac"; filename="d%22e%0D%0Af.txt"`,
		"Content-Type: text/plainX-Added: 1",
		"",
		"x",
		"--splicewire-boundary-0000--",
		"",
	}, "\r\n"))
}

func TestAnUnsentRequestCanBeRead(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPatch, "/api/fragments/{fragment}")
	runtime.PathArg(request, "fragment", "f1")
	runtime.Query(request, "notify", true)
	request.Member("title", "A title")
	request.Refusal(runtime.RefusalOf[struct{}](409, "code"))

	noError(t, request.Err())
	equal(t, request.Method(), runtime.MethodPatch)
	equal(t, request.Path(), "/api/fragments/f1")
	same(t, request.Query(), []runtime.Pair{{Name: "notify", Value: "1"}})
	equal(t, request.RawQuery(), "notify=1")
	equal(t, request.ContentType(), "application/json")
	equal(t, string(request.Body()), `{"title":"A title"}`)
	equal(t, len(request.Refusals()), 1)
	equal(t, request.Refusals()[0].Status(), 409)
	same(t, request.Refusals()[0].Required(), []string{"code"})
}
