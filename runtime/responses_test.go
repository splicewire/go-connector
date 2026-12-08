package runtime_test

import (
	"testing"

	"github.com/splicewire/go-connector/runtime"
)

type fragment struct {
	ID    string       `json:"id"`
	Title string       `json:"title"`
	Note  *string      `json:"note"`
	Count int64        `json:"count"`
	Kind  fragmentKind `json:"kind"`
	Tags  []string     `json:"tags"`
}

func TestARecordIsReadFromTheDataEnvelope(t *testing.T) {
	response := answered(t, 200, `{"data":{"id":"f1","title":"A title","note":"n","count":3,"kind":"note","tags":["a"]},"meta":{}}`)

	record, err := runtime.Data[fragment](response)

	noError(t, err)
	same(t, record, fragment{ID: "f1", Title: "A title", Note: ptr("n"), Count: 3, Kind: "note", Tags: []string{"a"}})
}

func TestAnOptionalMemberReadsMissingAndNullAlike(t *testing.T) {
	for _, body := range []string{
		`{"data":{"id":"f1","title":"A title"}}`,
		`{"data":{"id":"f1","title":"A title","note":null,"tags":null}}`,
	} {
		record, err := runtime.Data[fragment](answered(t, 200, body))

		noError(t, err)
		equal(t, record.Note == nil, true)
		equal(t, record.Tags == nil, true)
	}
}

func TestAMissingRequiredMemberIsTheZeroValue(t *testing.T) {
	record, err := runtime.Data[fragment](answered(t, 200, `{"data":{"id":"f1"}}`))

	noError(t, err)
	equal(t, record.ID, "f1")
	equal(t, record.Title, "")
	equal(t, record.Count, int64(0))
	equal(t, record.Kind, fragmentKind(""))
}

func TestAMemberOfAnotherTypeIsADecodeErrorThatCarriesTheResponse(t *testing.T) {
	response := answered(t, 200, `{"data":{"id":"f1","count":"three"}}`)

	_, err := runtime.Data[fragment](response)

	held := undecodable(t, err, "data does not decode as runtime_test.fragment")
	equal(t, held.Response, response)
	equal(t, held.Status(), 200)
	equal(t, held.Response.Text(), `{"data":{"id":"f1","count":"three"}}`)
}

func TestDecodingIgnoresMembersATypeDoesNotDeclare(t *testing.T) {
	record, err := runtime.Data[fragment](answered(t, 200, `{"data":{"id":"f1","added_later":{"a":[1,2]}}}`))

	noError(t, err)
	equal(t, record.ID, "f1")
}

func TestAnEnumValueTheClientDoesNotKnowPassesThrough(t *testing.T) {
	record, err := runtime.Data[fragment](answered(t, 200, `{"data":{"id":"f1","kind":"added-later"}}`))

	noError(t, err)
	equal(t, record.Kind, fragmentKind("added-later"))
}

func TestAMissingEnvelopeReadsAsAnEmptyRecord(t *testing.T) {
	for _, body := range []string{"", "{}", `{"data":null}`, `{"meta":{}}`, `[1,2]`, `"text"`, "3"} {
		record, err := runtime.Data[fragment](answered(t, 200, body))

		noError(t, err)
		same(t, record, fragment{})
	}
}

func TestAListIsReadFromTheDataEnvelope(t *testing.T) {
	response := answered(t, 200, `{"data":[{"id":"f1","title":"One"},{"id":"f2","title":"Two"}],"links":{}}`)

	records, err := runtime.DataList[fragment](response)

	noError(t, err)
	same(t, records, []fragment{{ID: "f1", Title: "One"}, {ID: "f2", Title: "Two"}})
}

func TestAMissingListIsEmpty(t *testing.T) {
	for _, body := range []string{"", "{}", `{"data":null}`, `{"data":[]}`, `[{"id":"f1"}]`} {
		records, err := runtime.DataList[fragment](answered(t, 200, body))

		noError(t, err)
		equal(t, records != nil, true)
		equal(t, len(records), 0)
	}
}

func TestAListThatDoesNotDecodeIsADecodeError(t *testing.T) {
	for _, body := range []string{`{"data":{"id":"f1"}}`, `{"data":"f1"}`, `{"data":3}`, `{"data":false}`} {
		_, err := runtime.DataList[fragment](answered(t, 200, body))
		undecodable(t, err, "data is not a list")
	}

	_, err := runtime.DataList[fragment](answered(t, 200, `{"data":[{"id":"f1"},{"id":2}]}`))
	undecodable(t, err, "data[1] does not decode as runtime_test.fragment")
}

func TestABodyThatIsNotJSONIsADecodeError(t *testing.T) {
	for _, body := range []string{"<html>", `{"data":`, " ", "{} {}"} {
		response := answered(t, 200, body)

		_, err := runtime.Data[fragment](response)
		undecodable(t, err, "the body is not JSON")
		_, err = runtime.DataList[fragment](response)
		undecodable(t, err, "the body is not JSON")
		_, err = runtime.Decode[fragment](response)
		undecodable(t, err, "the body is not JSON")
	}
}

func TestTheWholeBodyCanBeDecoded(t *testing.T) {
	record, err := runtime.Decode[fragment](answered(t, 200, `{"id":"f1","title":"A title"}`))
	noError(t, err)
	same(t, record, fragment{ID: "f1", Title: "A title"})

	empty, err := runtime.Decode[fragment](answered(t, 204, ""))
	noError(t, err)
	same(t, empty, fragment{})

	list, err := runtime.Decode[[]string](answered(t, 200, `["a","b"]`))
	noError(t, err)
	same(t, list, []string{"a", "b"})

	_, err = runtime.Decode[fragment](answered(t, 200, `["a","b"]`))
	undecodable(t, err, "the body does not decode as runtime_test.fragment")
}

func TestUntypedJSONIsTakenAtADottedPath(t *testing.T) {
	response := answered(t, 200, `{
		"data": {"token": {"plain": "abc", "scopes": ["read", "write"]}, "items": [{"id": "a"}, {"id": "b"}]},
		"data.token": {"whole": "name first"},
		"list": [[1, 2], [3, 4]]
	}`)

	for path, want := range map[string]string{
		"data.token":            `{"whole": "name first"}`,
		"data.token.scopes":     `["read", "write"]`,
		"data.items":            `[{"id": "a"}, {"id": "b"}]`,
		"data.items.1":          `{"id": "b"}`,
		"list.1":                `[3, 4]`,
		"data.items.01":         `[]`,
		"data.items.2":          `[]`,
		"data.items.-1":         `[]`,
		"data.items.id":         `[]`,
		"data.missing":          `[]`,
		"data.token.plain":      `[]`,
		"data.token.plain.more": `[]`,
		"data.items.1.id.more":  `[]`,
		"nowhere.at.all":        `[]`,
		"":                      `[]`,
	} {
		found, err := response.FindAt(path)
		noError(t, err)
		equal(t, string(found.JSON()), want)
	}

	whole, err := response.Find()
	noError(t, err)
	sameJSON(t, whole.JSON(), response.Text())
}

func TestUntypedJSONIsTheBytesThatArrived(t *testing.T) {
	response := answered(t, 200, `{"data":{"z":1,"a":12345678901234567890,"price":1.10,"text":"<&>"}}`)

	found, err := response.FindAt("data")

	noError(t, err)
	equal(t, string(found.JSON()), `{"z":1,"a":12345678901234567890,"price":1.10,"text":"<&>"}`)
}

func TestAValueThatIsNotAListOrAnObjectReadsAsAnEmptyList(t *testing.T) {
	for _, body := range []string{`"text"`, "3", "true", "null"} {
		found, err := answered(t, 200, body).Find()
		noError(t, err)
		equal(t, string(found.JSON()), "[]")
	}

	empty, err := answered(t, 204, "").Find()
	noError(t, err)
	equal(t, string(empty.JSON()), "{}")

	for _, path := range []string{"data.text", "data.number", "data.flag", "data.nothing", "data.absent"} {
		found, err := answered(t, 200, `{"data":{"text":"a","number":3,"flag":true,"nothing":null}}`).FindAt(path)
		noError(t, err)
		equal(t, string(found.JSON()), "[]")
	}
}

func TestARequiredMemberMustBeANonEmptyString(t *testing.T) {
	response := answered(t, 200, `{"data":{"token":"abc","empty":"","nothing":null,"number":5,"list":["a"],"nested":{"token":"x"}}}`)
	found, err := response.FindAt("data")
	noError(t, err)

	kept, err := found.Requires("token")
	noError(t, err)
	equal(t, kept, found)

	for _, member := range []string{"empty", "nothing", "number", "list", "absent", "nested.token"} {
		_, err := found.Requires(member)
		held := undecodable(t, err, "the response requires a non-empty string at "+member)
		equal(t, held.Response, response)
	}

	notAnObject, err := response.FindAt("data.list")
	noError(t, err)
	_, err = notAnObject.Requires("0")
	undecodable(t, err, "the response requires a non-empty string at 0")
}

func TestAStringIsTakenAtADottedPath(t *testing.T) {
	response := answered(t, 200, `{"data":{"token":{"plain":"abc"},"urls":["https://a.example.test"]}}`)

	found, err := response.FindAt("data.token.plain")
	noError(t, err)
	text, err := found.Text()
	noError(t, err)
	equal(t, text, "abc")

	found, err = response.FindAt("data.urls.0")
	noError(t, err)
	text, err = found.Text()
	noError(t, err)
	equal(t, text, "https://a.example.test")

	whole, err := answered(t, 200, `"just text"`).Find()
	noError(t, err)
	text, err = whole.Text()
	noError(t, err)
	equal(t, text, "just text")
}

func TestAnythingButANonEmptyStringIsADecodeError(t *testing.T) {
	response := answered(t, 200, `{"data":{"empty":"","nothing":null,"number":5,"list":["a"],"object":{}}}`)

	for _, path := range []string{"data.empty", "data.nothing", "data.number", "data.list", "data.object", "data.absent"} {
		found, err := response.FindAt(path)
		noError(t, err)
		_, err = found.Text()
		undecodable(t, err, "the response requires a non-empty string at "+path)
	}

	whole, err := response.Find()
	noError(t, err)
	_, err = whole.Text()
	undecodable(t, err, "the response requires a non-empty string at the body")
}

func TestARawResponseKeepsStatusHeadersAndBytes(t *testing.T) {
	client, recorder := bearer(t)
	answer := runtime.NewResponse(202, []byte{0x00, 0xFF, 0x10})
	answer.Headers.Set("Content-Type", "application/octet-stream")
	answer.Headers.Add("X-Trace", "one")
	answer.Headers.Add("X-Trace", "two")
	recorder.Answer(answer)

	response := send(t, client, get())

	equal(t, response.Status, 202)
	same(t, response.Body, []byte{0x00, 0xFF, 0x10})
	equal(t, response.Header("content-type"), "application/octet-stream")
	equal(t, response.Header("CONTENT-TYPE"), "application/octet-stream")
	equal(t, response.Header("x-trace"), "one")
	same(t, response.Headers.Values("X-Trace"), []string{"one", "two"})
	equal(t, response.Header("x-absent"), "")
}

func TestAResponseFixtureThatIsNotJSONPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatalf("a fixture that is not JSON was accepted")
		}
	}()

	runtime.JSONResponse(200, make(chan int))
}

func TestOnly200To299IsSuccess(t *testing.T) {
	for status, success := range map[int]bool{199: false, 200: true, 204: true, 299: true, 300: false, 404: false, 500: false} {
		equal(t, runtime.NewResponse(status, nil).IsSuccess(), success)
	}
}

func TestAFoundValueIsCheckedOneRequiredMemberAtATime(t *testing.T) {
	response := answered(t, 200, `{"data":{"token":"abc","type":"Bearer","expires":null}}`)
	found, err := response.FindAt("data")
	noError(t, err)

	found, err = found.Requires("token")
	noError(t, err)
	found, err = found.Requires("type")
	noError(t, err)
	equal(t, string(found.JSON()), `{"token":"abc","type":"Bearer","expires":null}`)

	_, err = found.Requires("expires")
	undecodable(t, err, "the response requires a non-empty string at expires")
}

func TestAFoundValueReadsAsJSONOrAsAString(t *testing.T) {
	response := answered(t, 200, `{"data":{"name":"abc","list":[1,2]}}`)

	name, err := response.FindAt("data.name")
	noError(t, err)
	equal(t, string(name.JSON()), "[]")
	text, err := name.Text()
	noError(t, err)
	equal(t, text, "abc")

	list, err := response.FindAt("data.list")
	noError(t, err)
	equal(t, string(list.JSON()), "[1,2]")
	_, err = list.Text()
	undecodable(t, err, "the response requires a non-empty string at data.list")
}

func TestFindingInABodyThatIsNotJSONIsADecodeError(t *testing.T) {
	response := answered(t, 200, "<html>")

	_, err := response.Find()
	held := undecodable(t, err, "the body is not JSON")
	equal(t, held.Response, response)
	equal(t, err.Error(), "splicewire: the response could not be read: the body is not JSON")

	_, err = response.FindAt("data")
	undecodable(t, err, "the body is not JSON")
}
