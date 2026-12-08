package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
)

// Response is a response as it came back: status, headers and body bytes.
type Response struct {
	// Status is the HTTP status.
	Status int
	// Headers is the response headers.
	Headers http.Header
	// Body is the body, as the bytes that arrived.
	Body []byte
}

// NewResponse is a response with this status and body and no headers.
func NewResponse(status int, body []byte) *Response {
	return &Response{Status: status, Headers: http.Header{}, Body: body}
}

// JSONResponse is a response whose body is this value as JSON. It is what a test queues on a
// [Recorder]. A value that cannot be written as JSON panics, because only a test's own fixture
// can be at fault.
func JSONResponse(status int, value any) *Response {
	body, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("runtime: JSONResponse was given a value that is not JSON: %v", err))
	}
	response := NewResponse(status, body)
	response.Headers.Set("Content-Type", "application/json")
	return response
}

// IsSuccess says whether the status is inside 200 to 299.
func (r *Response) IsSuccess() bool {
	return r.Status >= 200 && r.Status <= 299
}

// Header is the first value of a header, by a name in any case. A header that is not there is "".
func (r *Response) Header(name string) string {
	return r.Headers.Get(name)
}

// Text is the body as text.
func (r *Response) Text() string {
	return string(r.Body)
}

// Data is the record under the data member.
//
// A missing or null data member reads as an empty object, so every member of the record is its
// zero value. A body that is not JSON, or a member of another type than the record declares, is a
// decode error. The error names the place and the Go type and nothing of what the body held.
func Data[T any](r *Response) (T, error) {
	var record T
	envelope, err := r.envelope()
	if err != nil {
		return record, err
	}
	if envelope == nil {
		envelope = json.RawMessage("{}")
	}
	if err := json.Unmarshal(envelope, &record); err != nil {
		var none T
		return none, r.undecodable("data does not decode as %s", typeName[T]())
	}
	return record, nil
}

// DataList is the list of records under the data member.
//
// A missing or null data member is an empty list. Anything else that is not a list is a decode
// error, and so is an element that is not the record.
func DataList[T any](r *Response) ([]T, error) {
	envelope, err := r.envelope()
	if err != nil {
		return nil, err
	}
	if envelope == nil {
		return []T{}, nil
	}
	elements, ok := list(envelope)
	if !ok {
		return nil, r.undecodable("data is not a list")
	}
	records := make([]T, len(elements))
	for index, element := range elements {
		if err := json.Unmarshal(element, &records[index]); err != nil {
			return nil, r.undecodable("data[%d] does not decode as %s", index, typeName[T]())
		}
	}
	return records, nil
}

// Decode is the whole body as a T, with no envelope. An empty body reads as an empty object.
func Decode[T any](r *Response) (T, error) {
	var decoded T
	body, err := r.value()
	if err != nil {
		return decoded, err
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		var none T
		return none, r.undecodable("the body does not decode as %s", typeName[T]())
	}
	return decoded, nil
}

// Find is the whole body, to be read as untyped JSON or as a string. A body that is not JSON is a
// decode error.
func (r *Response) Find() (*Found, error) {
	body, err := r.value()
	if err != nil {
		return nil, err
	}
	return &Found{response: r, value: body}, nil
}

// FindAt is the value at a path in the body. The path is tried as one member name first, then as
// segments between dots, where a whole number indexes a list. A path that leads nowhere finds
// null.
func (r *Response) FindAt(path string) (*Found, error) {
	body, err := r.value()
	if err != nil {
		return nil, err
	}
	return &Found{response: r, value: at(body, path), place: path}, nil
}

// value is the body as JSON text. An empty body reads as an empty object.
func (r *Response) value() (json.RawMessage, error) {
	if len(r.Body) == 0 {
		return json.RawMessage("{}"), nil
	}
	if !json.Valid(r.Body) {
		return nil, r.undecodable("the body is not JSON")
	}
	return json.RawMessage(bytes.TrimSpace(r.Body)), nil
}

// envelope is the data member of the body, or nil when the body is not an object, has no such
// member or holds null there.
func (r *Response) envelope() (json.RawMessage, error) {
	body, err := r.value()
	if err != nil {
		return nil, err
	}
	members, ok := object(body)
	if !ok {
		return nil, nil
	}
	data, held := members["data"]
	if !held || kindOf(data) == 'n' {
		return nil, nil
	}
	return data, nil
}

// undecodable is a decode error. Its message is a place and, where a decoder refused the value, the
// Go type it was read as. The decoder's own error is never part of it and is not kept as the
// cause: it quotes what it could not read, a number or a string out of the body. The response is
// on the error for whoever needs the body.
func (r *Response) undecodable(format string, args ...any) *Error {
	return &Error{Kind: KindDecode, Message: fmt.Sprintf(format, args...), Response: r}
}

// typeName is the name of T as Go writes it, api.Fragment for one.
func typeName[T any]() string {
	return reflect.TypeOf((*T)(nil)).Elem().String()
}

// Found is a value found in a response body, before it is read as what the method returns.
type Found struct {
	response *Response
	value    json.RawMessage
	place    string
}

// Requires checks that the found value holds a non-empty string at a member. A method names each
// member its result has to hold, and a response without one is a decode error.
func (f *Found) Requires(member string) (*Found, error) {
	if members, ok := object(f.value); ok {
		if _, ok := nonEmptyString(members[member]); ok {
			return f, nil
		}
	}
	return nil, f.response.undecodable("the response requires a non-empty string at %s", member)
}

// JSON is the found value as untyped JSON: a list or an object as it arrived, and an empty list
// for anything else, a value that is not there included.
func (f *Found) JSON() json.RawMessage {
	switch kindOf(f.value) {
	case '[', '{':
		return f.value
	default:
		return json.RawMessage("[]")
	}
}

// Text is the found value as a string. Anything but a non-empty string is a decode error.
func (f *Found) Text() (string, error) {
	if text, ok := nonEmptyString(f.value); ok {
		return text, nil
	}
	place := f.place
	if place == "" {
		place = "the body"
	}
	return "", f.response.undecodable("the response requires a non-empty string at %s", place)
}

// at is the value at a path, or nil when the path leads nowhere.
func at(value json.RawMessage, path string) json.RawMessage {
	if members, ok := object(value); ok {
		if member, held := members[path]; held {
			return member
		}
	}
	current := value
	for _, segment := range strings.Split(path, ".") {
		if members, ok := object(current); ok {
			member, held := members[segment]
			if !held {
				return nil
			}
			current = member
			continue
		}
		elements, ok := list(current)
		index, err := strconv.Atoi(segment)
		if !ok || err != nil || index < 0 || index >= len(elements) || strconv.Itoa(index) != segment {
			return nil
		}
		current = elements[index]
	}
	return current
}

// object is the members of a JSON object, each as the text it arrived in.
func object(value []byte) (map[string]json.RawMessage, bool) {
	if kindOf(value) != '{' {
		return nil, false
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(value, &members); err != nil {
		return nil, false
	}
	return members, true
}

// list is the elements of a JSON list, each as the text it arrived in.
func list(value []byte) ([]json.RawMessage, bool) {
	var elements []json.RawMessage
	if kindOf(value) != '[' || json.Unmarshal(value, &elements) != nil {
		return nil, false
	}
	return elements, true
}

// nonEmptyString is a JSON value that is a non-empty string.
func nonEmptyString(value []byte) (string, bool) {
	if kindOf(value) != '"' {
		return "", false
	}
	var text string
	if err := json.Unmarshal(value, &text); err != nil || text == "" {
		return "", false
	}
	return text, true
}

// kindOf is the first byte of a JSON value, which names its kind: { an object, [ a list, " a
// string, n null. Nothing at all is 0.
func kindOf(value []byte) byte {
	trimmed := bytes.TrimLeft(value, " \t\r\n")
	if len(trimmed) == 0 {
		return 0
	}
	return trimmed[0]
}
