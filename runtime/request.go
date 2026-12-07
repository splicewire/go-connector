package runtime

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Method is the HTTP method of a request.
type Method string

// The methods a request can have.
const (
	MethodGet    Method = "GET"
	MethodPost   Method = "POST"
	MethodPut    Method = "PUT"
	MethodPatch  Method = "PATCH"
	MethodDelete Method = "DELETE"
)

// Pair is one query argument: its name and its value, before either is percent-encoded.
type Pair struct {
	Name  string
	Value string
}

type bodyKind int

const (
	noBody bodyKind = iota
	objectBody
	payloadBody
	multipartBody
)

// Request is one request, before it is sent.
//
// A method builds it from its arguments, one helper call for each. A helper that cannot do what
// it is asked does not return an error: the request keeps the first one, [Request.Err] reports it,
// and [Client.Do] returns it without sending anything. So a request is built as a run of plain
// statements and checked once.
//
// A request is not safe to change from two goroutines at once. Once built it can be sent any
// number of times.
type Request struct {
	method   Method
	path     string
	query    []Pair
	kind     bodyKind
	members  map[string][]byte
	payload  json.RawMessage
	parts    []BodyPart
	refusals []Refusal
	err      error
}

// NewRequest is a request for this method and path. The path starts at the API root (/api/…), and
// an argument in it is written as {name} and filled in with [PathArg].
func NewRequest(method Method, path string) *Request {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	request := &Request{method: method, path: path}
	switch method {
	case MethodGet, MethodPost, MethodPut, MethodPatch, MethodDelete:
	default:
		request.fail(configError("the method %q is not GET, POST, PUT, PATCH or DELETE", string(method)))
	}
	return request
}

// PathArg writes a path argument in place of {name}, percent-encoded as one path segment.
//
// An empty value, "." and ".." are a configuration error, and so is a name the path does not hold.
func PathArg[T Scalar](r *Request, name string, value T) {
	placeholder := "{" + name + "}"
	if !strings.Contains(r.path, placeholder) {
		r.fail(configError("the path %s has no argument %s", r.path, name))
		return
	}
	segment, err := PathSegment(value)
	if err != nil {
		r.fail(err)
		return
	}
	r.path = strings.ReplaceAll(r.path, placeholder, segment)
}

// Query adds a query argument.
func Query[T Scalar](r *Request, name string, value T) {
	r.query = append(r.query, Pair{Name: name, Value: wire(value)})
}

// QueryOpt adds a query argument when it has a value. An unset argument is not sent.
func QueryOpt[T Scalar](r *Request, name string, value *T) {
	if value != nil {
		Query(r, name, *value)
	}
}

// QueryOr adds a query argument, or the default the API declares for it when it is unset.
func QueryOr[T Scalar](r *Request, name string, value *T, unset T) {
	if value != nil {
		Query(r, name, *value)
		return
	}
	Query(r, name, unset)
}

// QueryList adds a list as name[0]=a&name[1]=b. An unset or empty list sends nothing.
func QueryList[T Scalar](r *Request, name string, values []T) {
	for index, value := range values {
		Query(r, name+"["+strconv.Itoa(index)+"]", value)
	}
}

// QueryFamily adds a family of query arguments as prefix[key]=value, in the order of their keys.
// An unset or empty family sends nothing.
func (r *Request) QueryFamily(prefix string, values map[string]string) *Request {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		r.query = append(r.query, Pair{Name: prefix + "[" + key + "]", Value: values[key]})
	}
	return r
}

// Member sets one member of a JSON object body. A body that is not an object yet becomes one. An
// unset optional value (a nil pointer) is sent as null, because every body argument is a member,
// always.
func (r *Request) Member(name string, value any) *Request {
	written, err := toJSON(map[string]any{name: value})
	if err != nil {
		r.fail(err)
		return r
	}
	if r.kind != objectBody {
		r.clearBody()
		r.kind = objectBody
		r.members = map[string][]byte{}
	}
	// One member as it stands inside an object: "name":value.
	r.members[name] = written[1 : len(written)-1]
	return r
}

// MemberOr sets a member, or the default the API declares for it when it is unset: nil, or a nil
// pointer, list or map.
func (r *Request) MemberOr(name string, value, unset any) *Request {
	if isUnset(value) {
		return r.Member(name, unset)
	}
	return r.Member(name, value)
}

// MemberOrJSON sets a member, or its unset value given as JSON text ("[]" for a list the API reads
// as empty).
func (r *Request) MemberOrJSON(name string, value any, unset string) *Request {
	if !isUnset(value) {
		return r.Member(name, value)
	}
	written, err := unsetJSON(unset)
	if err != nil {
		r.fail(err)
		return r
	}
	return r.Member(name, written)
}

// Payload sets a collapsed body: the one argument is the body, sent as given.
func (r *Request) Payload(value any) *Request {
	written, err := toJSON(value)
	if err != nil {
		r.fail(err)
		return r
	}
	r.clearBody()
	r.kind = payloadBody
	r.payload = written
	return r
}

// PayloadOrJSON sets a collapsed body, or its unset value given as JSON text.
func (r *Request) PayloadOrJSON(value any, unset string) *Request {
	if !isUnset(value) {
		return r.Payload(value)
	}
	written, err := unsetJSON(unset)
	if err != nil {
		r.fail(err)
		return r
	}
	return r.Payload(written)
}

// File adds the file of an upload as a multipart part, under its own file name.
func (r *Request) File(name string, file File) *Request {
	contentType := file.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return r.push(BodyPart{Name: name, FileName: file.Name, ContentType: contentType, Content: file.Content})
}

// Part adds a scalar as a multipart part.
func Part[T Scalar](r *Request, name string, value T) {
	r.push(BodyPart{Name: name, Content: []byte(wire(value))})
}

// PartOpt adds a scalar as a multipart part when it has a value. An unset one is left out.
func PartOpt[T Scalar](r *Request, name string, value *T) {
	if value != nil {
		Part(r, name, *value)
	}
}

// PartOr adds a scalar as a multipart part, or the default the API declares for it when it is
// unset.
func PartOr[T Scalar](r *Request, name string, value *T, unset T) {
	if value != nil {
		Part(r, name, *value)
		return
	}
	Part(r, name, unset)
}

// PartList adds a list as one multipart part for each element, all under the same name. An unset
// or empty list adds nothing.
func PartList[T Scalar](r *Request, name string, values []T) {
	for _, value := range values {
		Part(r, name, value)
	}
}

// PartValues adds a list of JSON values as one multipart part for each element. A string is
// written as it is and a whole number in decimal. Any other value has no one spelling in a part,
// and is a configuration error. An unset or empty list adds nothing.
func (r *Request) PartValues(name string, values []any) *Request {
	for _, value := range values {
		written, ok := partSpelling(value)
		if !ok {
			r.fail(configError("the part %s cannot hold %s: a part is a string or a whole number", name, described(value)))
			return r
		}
		r.push(BodyPart{Name: name, Content: []byte(written)})
	}
	return r
}

// Refusal declares a refusal the operation can answer with.
func (r *Request) Refusal(refusal Refusal) *Request {
	if refusal.decode == nil {
		r.fail(configError("a refusal is declared with RefusalOf"))
		return r
	}
	r.refusals = append(r.refusals, refusal)
	return r
}

// Err says what is wrong with the request as it stands: the first error a helper met, or a path
// argument nothing filled in. It is nil for a request that can be sent.
func (r *Request) Err() error {
	if r.err != nil {
		return r.err
	}
	if strings.Contains(r.path, "{") {
		return configError("the path %s has an argument that was not given", r.path)
	}
	return nil
}

// Method is the HTTP method.
func (r *Request) Method() Method {
	return r.method
}

// Path is the path, with its arguments percent-encoded.
func (r *Request) Path() string {
	return r.path
}

// Query is the query arguments as decoded names and values, in the order they were added.
func (r *Request) Query() []Pair {
	return append([]Pair(nil), r.query...)
}

// RawQuery is the query string as it is sent, names and values percent-encoded. A request with no
// query argument has none.
func (r *Request) RawQuery() string {
	var raw strings.Builder
	for index, pair := range r.query {
		if index > 0 {
			raw.WriteByte('&')
		}
		raw.WriteString(percentEncode(pair.Name))
		raw.WriteByte('=')
		raw.WriteString(percentEncode(pair.Value))
	}
	return raw.String()
}

// ContentType is the Content-Type of the body. A request with no body has none.
func (r *Request) ContentType() string {
	switch r.kind {
	case objectBody, payloadBody:
		return "application/json"
	case multipartBody:
		return "multipart/form-data; boundary=" + boundary(r.parts)
	default:
		return ""
	}
}

// Body is the body as the bytes to send. A request with no body has none.
func (r *Request) Body() []byte {
	switch r.kind {
	case objectBody:
		names := make([]string, 0, len(r.members))
		for name := range r.members {
			names = append(names, name)
		}
		sort.Strings(names)
		var body bytes.Buffer
		body.WriteByte('{')
		for index, name := range names {
			if index > 0 {
				body.WriteByte(',')
			}
			body.Write(r.members[name])
		}
		body.WriteByte('}')
		return body.Bytes()
	case payloadBody:
		return append([]byte(nil), r.payload...)
	case multipartBody:
		return encodeParts(r.parts, boundary(r.parts))
	default:
		return nil
	}
}

// Parts is the parts of a multipart body, in order. Any other request has none.
func (r *Request) Parts() []BodyPart {
	return append([]BodyPart(nil), r.parts...)
}

// Refusals is the refusals the operation declares.
func (r *Request) Refusals() []Refusal {
	return append([]Refusal(nil), r.refusals...)
}

// target is the path and the query string as they follow the base URL.
func (r *Request) target() string {
	if len(r.query) == 0 {
		return r.path
	}
	return r.path + "?" + r.RawQuery()
}

func (r *Request) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *Request) clearBody() {
	r.kind = noBody
	r.members = nil
	r.payload = nil
	r.parts = nil
}

func (r *Request) push(part BodyPart) *Request {
	if r.kind != multipartBody {
		r.clearBody()
		r.kind = multipartBody
	}
	r.parts = append(r.parts, part)
	return r
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]+$`)

// partSpelling is a JSON value as it is written into a multipart part: a string as it is, a whole
// number in decimal. No other value has one spelling there.
func partSpelling(value any) (string, bool) {
	if number, ok := value.(json.Number); ok {
		return number.String(), wholeNumber.MatchString(number.String())
	}
	held := reflect.ValueOf(value)
	switch held.Kind() {
	case reflect.String:
		return held.String(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(held.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(held.Uint(), 10), true
	case reflect.Float32, reflect.Float64:
		number := held.Float()
		if math.IsInf(number, 0) || math.IsNaN(number) || number != math.Trunc(number) {
			return "", false
		}
		return strconv.FormatFloat(number, 'f', -1, 64), true
	default:
		return "", false
	}
}

// described names the kind of a value a part cannot hold, without repeating the value.
func described(value any) string {
	if value == nil {
		return "null"
	}
	if _, written := value.(json.Number); written {
		return "a fraction"
	}
	switch reflect.ValueOf(value).Kind() {
	case reflect.Bool:
		return "a boolean"
	case reflect.Float32, reflect.Float64:
		return "a fraction"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "an object"
	default:
		return "a value that is not JSON"
	}
}
