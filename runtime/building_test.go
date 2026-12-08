package runtime_test

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/splicewire/go-connector/runtime"
)

func TestAPathArgumentIsWrittenIntoItsPlaceholder(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodGet, "/api/threads/{thread}/messages/{message}")
	runtime.PathArg(request, "thread", "t 1")
	runtime.PathArg(request, "message", int64(7))

	noError(t, request.Err())
	equal(t, request.Path(), "/api/threads/t%201/messages/7")
}

func TestAPathArgumentThatIsNotOneSegmentIsRefusedInAPlaceholderToo(t *testing.T) {
	for _, written := range []string{"", ".", ".."} {
		request := runtime.NewRequest(runtime.MethodGet, "/api/threads/{thread}")
		runtime.PathArg(request, "thread", written)

		misconfigured(t, request.Err(), "it would not be sent as one path segment")
	}
}

func TestAPathArgumentThePathDoesNotHoldIsAConfigurationError(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodGet, "/api/threads/{thread}")
	runtime.PathArg(request, "message", "m1")

	misconfigured(t, request.Err(), "the path /api/threads/{thread} has no argument message")
}

func TestAPathWithAnArgumentThatWasNotGivenIsNotSent(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodGet, "/api/threads/{thread}")

	misconfigured(t, request.Err(), "has an argument that was not given")
	_, err := client.Do(context.Background(), request)
	misconfigured(t, err, "the path /api/threads/{thread} has an argument that was not given")
	equal(t, len(recorder.Requests()), 0)
}

func TestTheFirstErrorAHelperMeetsIsTheOneReportedAndNothingIsSent(t *testing.T) {
	client, recorder := bearer(t)
	request := runtime.NewRequest(runtime.MethodPost, "/api/threads/{thread}")
	runtime.PathArg(request, "thread", "..")
	runtime.PathArg(request, "message", "m1")
	request.Member("title", make(chan int))

	misconfigured(t, request.Err(), "it would not be sent as one path segment")
	_, err := client.Do(context.Background(), request)
	misconfigured(t, err, "it would not be sent as one path segment")
	equal(t, len(recorder.Requests()), 0)
}

func TestAMethodThatIsNotOneOfTheFiveIsAConfigurationError(t *testing.T) {
	request := runtime.NewRequest(runtime.Method("TRACE"), "/api/fragments")

	misconfigured(t, request.Err(), "is not GET, POST, PUT, PATCH or DELETE")
}

func TestAnUnsetQueryArgumentWithADefaultSendsTheDefault(t *testing.T) {
	request := get()
	runtime.QueryOr(request, "per_page", (*int64)(nil), int64(25))
	runtime.QueryOr(request, "sort", ptr("title"), "created_at")

	same(t, request.Query(), []runtime.Pair{{Name: "per_page", Value: "25"}, {Name: "sort", Value: "title"}})
}

func TestAnUnsetListOrFamilySendsNothing(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	runtime.QueryList(request, "ids", []string(nil))
	runtime.QueryList(request, "kinds", []string{})
	request.QueryFamily("filter", nil)
	request.QueryFamily("meta", map[string]string{})
	runtime.PartList(request, "tags", []string(nil))
	request.PartValues("values", nil)

	noError(t, request.Err())
	equal(t, len(request.Query()), 0)
	equal(t, request.RawQuery(), "")
	equal(t, request.ContentType(), "")
	equal(t, len(request.Body()), 0)
}

func TestEveryBodyArgumentIsAMemberAndAnUnsetOneIsNull(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.Member("title", "A title")
	request.Member("note", (*string)(nil))
	request.Member("position", (*int64)(nil))

	noError(t, request.Err())
	equal(t, string(request.Body()), `{"note":null,"position":null,"title":"A title"}`)
	equal(t, request.ContentType(), "application/json")
}

func TestAnUnsetMemberWithADefaultSendsTheDefault(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	request.MemberOr("limit", (*int64)(nil), int64(10))
	request.MemberOr("offset", ptr(int64(40)), int64(0))
	request.MemberOr("kind", nil, "note")
	request.MemberOr("state", "open", "closed")
	request.MemberOrJSON("tags", []string(nil), "[]")
	request.MemberOrJSON("labels", []string{"a"}, "[]")
	request.MemberOrJSON("settings", map[string]any(nil), `{"open":true}`)

	noError(t, request.Err())
	sameJSON(t, request.Body(), `{"limit":10,"offset":40,"kind":"note","state":"open","tags":[],"labels":["a"],"settings":{"open":true}}`)
}

func TestAnUnsetValueThatIsNotJSONIsAConfigurationError(t *testing.T) {
	member := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	member.MemberOrJSON("tags", []string(nil), "[")
	misconfigured(t, member.Err(), "the unset value [ is not JSON")

	payload := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	payload.PayloadOrJSON(nil, "nothing")
	misconfigured(t, payload.Err(), "the unset value nothing is not JSON")
}

func TestACollapsedBodyIsItsOneArgument(t *testing.T) {
	given := runtime.NewRequest(runtime.MethodPut, "/api/settings")
	given.Payload(map[string]any{"theme": "dark", "sizes": []int{1, 2}})
	noError(t, given.Err())
	sameJSON(t, given.Body(), `{"theme":"dark","sizes":[1,2]}`)
	equal(t, given.ContentType(), "application/json")

	unset := runtime.NewRequest(runtime.MethodPut, "/api/settings")
	unset.PayloadOrJSON(map[string]any(nil), "[]")
	noError(t, unset.Err())
	equal(t, string(unset.Body()), "[]")

	set := runtime.NewRequest(runtime.MethodPut, "/api/settings")
	set.PayloadOrJSON([]string{"a"}, "[]")
	noError(t, set.Err())
	equal(t, string(set.Body()), `["a"]`)
}

// Section 10 of the contract lists this as a difference from the PHP client's bytes. PHP holds a
// record, a map and an untyped object as an array and writes an empty one as []. Here a value that
// is given is written as what it is, so each of the three is {} when it holds nothing. An argument
// left unset is another thing: it sends its unset value, which is [] in all three clients. The wire
// corpus keeps its values from being empty, so this test is what holds the difference.
func TestAGivenRecordMapOrObjectThatHoldsNothingIsAnEmptyObject(t *testing.T) {
	type record struct {
		Title *string `json:"title,omitempty"`
	}

	given := runtime.NewRequest(runtime.MethodPost, "/api/fragments")
	given.Member("record", record{})
	given.MemberOrJSON("map", map[string]string{}, "[]")
	given.MemberOrJSON("object", map[string]any{}, "[]")
	given.MemberOrJSON("list", []string{}, "[]")
	given.MemberOrJSON("unsetMap", map[string]string(nil), "[]")
	given.MemberOrJSON("unsetList", []string(nil), "[]")

	noError(t, given.Err())
	equal(t, string(given.Body()), `{"list":[],"map":{},"object":{},"record":{},"unsetList":[],"unsetMap":[]}`)

	for _, nothing := range []any{record{}, map[string]string{}, map[string]any{}} {
		collapsed := runtime.NewRequest(runtime.MethodPut, "/api/settings")
		collapsed.PayloadOrJSON(nothing, "[]")
		noError(t, collapsed.Err())
		equal(t, string(collapsed.Body()), "{}")
	}
}

func TestAMultipartBodyIsBuiltAPartAtATime(t *testing.T) {
	request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
	request.File("file", runtime.File{Name: "a.txt", Content: []byte("hello"), ContentType: "text/plain"})
	runtime.Part(request, "title", "A title")
	runtime.PartOpt(request, "note", (*string)(nil))
	runtime.PartOpt(request, "public", ptr(true))
	runtime.PartOr(request, "position", (*int64)(nil), int64(3))
	runtime.PartOr(request, "weight", ptr(0.5), 1.0)
	runtime.PartList(request, "tags", []string{"a", "b"})
	request.PartValues("values", []any{"x", 7, int64(8), json.Number("9"), 10.0, uint(11)})

	noError(t, request.Err())
	same(t, request.Parts(), []runtime.BodyPart{
		{Name: "file", FileName: "a.txt", ContentType: "text/plain", Content: []byte("hello")},
		{Name: "title", Content: []byte("A title")},
		{Name: "public", Content: []byte("1")},
		{Name: "position", Content: []byte("3")},
		{Name: "weight", Content: []byte("0.5")},
		{Name: "tags", Content: []byte("a")},
		{Name: "tags", Content: []byte("b")},
		{Name: "values", Content: []byte("x")},
		{Name: "values", Content: []byte("7")},
		{Name: "values", Content: []byte("8")},
		{Name: "values", Content: []byte("9")},
		{Name: "values", Content: []byte("10")},
		{Name: "values", Content: []byte("11")},
	})
	equal(t, request.ContentType(), "multipart/form-data; boundary=splicewire-boundary-0000")
}

func TestAJSONValueWithNoOneSpellingInAPartIsAConfigurationError(t *testing.T) {
	for _, refused := range []struct {
		name  string
		value any
	}{
		{"a fraction", 1.5},
		{"a fraction", json.Number("1.5")},
		{"a fraction", math.Inf(1)},
		{"a boolean", true},
		{"null", nil},
		{"a list", []any{"a"}},
		{"an object", map[string]any{"a": 1}},
		{"a value that is not JSON", make(chan int)},
	} {
		request := runtime.NewRequest(runtime.MethodPost, "/api/uploads")
		request.PartValues("values", []any{"kept", refused.value})

		if request.Err() == nil {
			t.Fatalf("%s was written into a part", refused.name)
		}
		misconfigured(t, request.Err(), "the part values cannot hold "+refused.name+": a part is a string or a whole number")
	}
}

func TestABoundArgumentTakesTheBoundValue(t *testing.T) {
	var unset *string
	noError(t, runtime.Bind("kind", &unset, "note"))
	equal(t, *unset, "note")

	set := ptr("note")
	noError(t, runtime.Bind("kind", &set, "note"))
	equal(t, *set, "note")

	noError(t, runtime.BindRequired("kind", "note", "note"))
	noError(t, runtime.BindRequired("position", int64(3), int64(3)))
}

func TestAnOptionalArgumentIsGivenAsAPointerToACopy(t *testing.T) {
	limit := int64(10)
	given := runtime.Ptr(limit)
	limit = 11

	equal(t, *given, int64(10))
	equal(t, *runtime.Ptr[int64](10), int64(10))
	equal(t, *runtime.Ptr("note"), "note")

	request := runtime.NewRequest(runtime.MethodGet, "/api/fragments")
	runtime.QueryOpt(request, "limit", runtime.Ptr[int64](10))
	same(t, request.Query(), []runtime.Pair{{Name: "limit", Value: "10"}})
}

func TestABoundArgumentSetToAnotherValueIsAConfigurationError(t *testing.T) {
	other := ptr("task")
	misconfigured(t, runtime.Bind("kind", &other, "note"), "kind is fixed by this method and was set to another value")
	equal(t, *other, "task")

	misconfigured(t, runtime.BindRequired("kind", "task", "note"), "kind is fixed by this method and was set to another value")
}
