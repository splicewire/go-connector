// Package conformance replays the requests the PHP client was recorded sending, through this
// client, and compares what each one puts on the wire.
//
// This file is written by hand. table_test.go is generated and says only how a method is called
// with the arguments of a case. Reading the cases, building the client each one asks for and
// comparing the requests are here, so a change to how requests are compared is one change and
// never a regeneration. The cases are in cases/, one file for each domain. They are recorded from
// the PHP client by splicewire/laravel-beam and are never edited by hand.
package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	splicewire "github.com/splicewire/go-connector"
	"github.com/splicewire/go-connector/api"
	"github.com/splicewire/go-connector/runtime"
)

// contract is the version of the contract the corpus is written for.
const contract = 1

// The base URL and the two tokens every case was recorded with.
const (
	baseURL    = "https://corpus.example.test"
	token      = "corpus-token"
	guestToken = "corpus-guest-token"
)

// compared is the headers that are compared. A client may send others.
var compared = []string{"accept", "authorization", "content-type", "x-guest-token"}

// TestReplay replays every case of the corpus. Each file is a subtest named for its domain, and
// each case in it a subtest named for its id, so go test -v prints one line for each case that
// was compared.
func TestReplay(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("cases", "*.json"))
	if err != nil {
		t.Fatalf("cases/ was not read: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("cases/ holds no file of the corpus, so nothing was replayed")
	}
	sort.Strings(files)

	replayed := map[string]bool{}
	for _, file := range files {
		domain := strings.TrimSuffix(filepath.Base(file), ".json")
		replayed[domain] = true
		t.Run(domain, func(t *testing.T) {
			replayDomain(t, file, domain)
		})
	}

	// A service with no file is a service none of whose requests was compared.
	var services []string
	for domain := range table {
		services = append(services, domain)
	}
	sort.Strings(services)
	for _, domain := range services {
		if !replayed[domain] {
			t.Errorf("the client has the service %s, and cases/ has no %s.json", domain, domain)
		}
	}
}

// replayDomain replays the cases of one file.
func replayDomain(t *testing.T, file, domain string) {
	corpus := readCorpus(t, file, domain)

	service, ok := table[domain]
	if !ok {
		t.Fatalf("%s holds the cases of %s, and the client has no service of that name", file, domain)
	}

	for _, recorded := range corpus.Cases {
		t.Run(recorded.ID, func(t *testing.T) {
			replayCase(t, domain, service, recorded)
		})
	}

	if !t.Failed() {
		t.Logf("%s: %d cases replayed", domain, len(corpus.Cases))
	}
}

// replayCase calls the method a case names, through a client that records, and fails the case
// when what was sent is not what the PHP client sent.
func replayCase(t *testing.T, domain string, service func(c *call), recorded wireCase) {
	recorder := runtime.NewRecorder()
	client, err := recorded.Auth.client(recorder)
	if err != nil {
		t.Fatalf("the client of the case was not built: %v", err)
	}

	c := &call{
		t:       t,
		ctx:     context.Background(),
		client:  client,
		domain:  domain,
		method:  recorded.Method,
		request: recorded.Request,
		given:   recorded.Arguments,
		read:    map[string]bool{},
	}
	service(c)

	if !c.made {
		c.fault("the table read the case and called no method")
	}

	var differences []string
	for _, name := range c.unread() {
		differences = append(differences, fmt.Sprintf("the case gives `%s`, and the method was not called with it", name))
	}

	switch requests := recorder.Requests(); {
	case len(requests) == 1:
		differences = append(differences, recorded.Expect.differences(requests[0])...)
	case len(requests) == 0 && c.failure != "":
		differences = append(differences, "nothing was sent: "+c.failure)
	case len(requests) == 0:
		differences = append(differences, "nothing was sent")
	default:
		differences = append(differences, fmt.Sprintf("%d requests were sent", len(requests)))
	}

	if len(differences) > 0 {
		t.Fatalf("%s\n    %s", recorded.Request, strings.Join(differences, "\n    "))
	}
}

// call is one case as the generated table reads it: the client the case asks for, the method it
// names and its arguments, by the names the API gives them. It keeps which arguments were read,
// because an argument the table never passes on would otherwise go unsent and unnoticed.
//
// A case that cannot be turned into a call ends there, with the reason as its only failure.
type call struct {
	t       *testing.T
	ctx     context.Context
	client  *api.Client
	domain  string
	method  string
	request string

	given map[string]json.RawMessage
	read  map[string]bool

	// made says the method was called. failure is why the call failed, which is the only lead when
	// it sent nothing.
	made    bool
	failure string
}

// required reads an argument the method cannot be called without.
func (c *call) required(name string, into any) {
	c.t.Helper()
	if !c.optional(name, into) {
		c.fault("the case gives no `%s`, and the method requires one", name)
	}
}

// optional reads an argument the caller may leave out, and says whether the case gave it. A case
// that does not give it leaves it out.
func (c *call) optional(name string, into any) bool {
	c.t.Helper()
	c.read[name] = true
	raw, ok := c.given[name]
	if !ok {
		return false
	}
	if isNull(raw) {
		c.fault("the case gives `%s` as null, which is neither a value nor leaving it out", name)
	}
	if err := strict(raw, into); err != nil {
		c.fault("the argument `%s` is not a value of the type the method takes: %v", name, err)
	}
	return true
}

// file reads the file of an upload, which a case gives as its name and its content.
func (c *call) file(name string, into *runtime.File) {
	c.t.Helper()
	var upload struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	c.read[name] = true
	raw, ok := c.given[name]
	if !ok {
		c.fault("the case gives no `%s`, and the method requires one", name)
	}
	if isNull(raw) {
		c.fault("the case gives `%s` as null, which is neither a value nor leaving it out", name)
	}
	if err := object(raw, &upload, []string{"filename", "content"}); err != nil {
		c.fault("the argument `%s` is not a value of the type the method takes: %v", name, err)
	}
	*into = runtime.File{Name: upload.Filename, Content: []byte(upload.Content)}
}

// fixed sets a field to the value a method fixes its argument to, from the value's JSON. The
// method refuses any other value there, so the table gives it the one it takes.
func (c *call) fixed(text string, into any) {
	c.t.Helper()
	if err := strict([]byte(text), into); err != nil {
		c.fault("the fixed value %s is not a value of the type the method takes: %v", text, err)
	}
}

// positional reads a path argument, which a method takes by position.
func positional[T any](c *call, name string) T {
	c.t.Helper()
	var value T
	c.required(name, &value)
	return value
}

// sent takes what a method returned. What it returned is not compared, only what it sent, and
// most calls fail: the recorder answers every request with an empty object.
func (c *call) sent(_ any, err error) {
	c.made = true
	if err != nil {
		c.failure = err.Error()
	}
}

// unknown ends a case that names a method the table has no call for.
func (c *call) unknown() {
	c.t.Helper()
	c.fault("the client has no method `%s` of %s to call", c.method, c.domain)
}

// fault ends the case: it could not be turned into a call.
func (c *call) fault(format string, arguments ...any) {
	c.t.Helper()
	c.t.Fatalf("%s\n    %s", c.request, fmt.Sprintf(format, arguments...))
}

// unread is the arguments the case gives that the table did not read, in name order.
func (c *call) unread() []string {
	var names []string
	for name := range c.given {
		if !c.read[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// corpusFile is one file of the corpus.
type corpusFile struct {
	Contract int        `json:"contract"`
	Domain   string     `json:"domain"`
	Cases    []wireCase `json:"cases"`
	// Uncased is the methods no case could be written for, each with its reason. They are not
	// replayed.
	Uncased []uncased `json:"uncased"`
}

func (f *corpusFile) UnmarshalJSON(data []byte) error {
	type plain corpusFile
	return object(data, (*plain)(f), []string{"contract", "domain", "cases", "uncased"})
}

// uncased is a method no case could be written for, and why: the method, the reason and a
// sentence of detail, all three there, none of them null, the method and the detail not empty or
// blank, and nothing else. An entry that is anything else refuses the file, so a file with no case
// cannot pass on an entry that names no method.
type uncased struct {
	Method string        `json:"method"`
	Reason uncasedReason `json:"reason"`
	Detail string        `json:"detail"`
}

func (u *uncased) UnmarshalJSON(data []byte) error {
	type plain uncased
	if err := object(data, (*plain)(u), []string{"method", "reason", "detail"}); err != nil {
		return err
	}
	if strings.TrimSpace(u.Method) == "" {
		return errors.New("the field `method` names no method")
	}
	if strings.TrimSpace(u.Detail) == "" {
		return errors.New("the field `detail` says nothing")
	}
	return nil
}

// uncasedReason is why a method has no case. The list is closed: it is the reasons the recorder
// in splicewire/laravel-beam can give.
type uncasedReason string

func (r *uncasedReason) UnmarshalJSON(data []byte) error {
	var text string
	if err := strict(data, &text); err != nil {
		return err
	}
	switch text {
	case "pathArgumentType", "pathValueReserved", "typeHasNoValue", "requiredCycle", "emptyRecord":
		*r = uncasedReason(text)
		return nil
	default:
		return fmt.Errorf("unknown reason `%s`: a method has no case for pathArgumentType, pathValueReserved, typeHasNoValue, requiredCycle or emptyRecord", text)
	}
}

// readCorpus reads one file of the corpus. A file that is not one is refused whole.
func readCorpus(t *testing.T, file, domain string) corpusFile {
	t.Helper()

	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the corpus file %s was not read: %v", file, err)
	}

	recorded, err := parseCorpus(text, domain)
	if err != nil {
		t.Fatalf("%s %v", file, err)
	}

	return recorded
}

// parseCorpus reads the bytes of one file of the corpus, the file of the domain named. Its error
// says what is wrong with them and begins with the verb, so it reads on from the file's name.
func parseCorpus(text []byte, domain string) (corpusFile, error) {
	var recorded corpusFile
	if err := strict(text, &recorded); err != nil {
		return corpusFile{}, fmt.Errorf("is not a file of the corpus: %v", err)
	}
	if recorded.Contract != contract {
		return corpusFile{}, errors.New("is written for another version of the contract")
	}
	if recorded.Domain != domain {
		return corpusFile{}, errors.New("holds the cases of another domain")
	}
	if len(recorded.Cases) == 0 && len(recorded.Uncased) == 0 {
		return corpusFile{}, errors.New("has no case and names no method without one, so it proves nothing")
	}

	return recorded, nil
}

// wireCase is one recorded call: the method, its arguments, and the request the PHP client put on
// the wire for them.
type wireCase struct {
	ID        string                     `json:"id"`
	Request   string                     `json:"request"`
	Method    string                     `json:"method"`
	Auth      auth                       `json:"auth"`
	Arguments map[string]json.RawMessage `json:"arguments"`
	Expect    expect                     `json:"expect"`
}

func (c *wireCase) UnmarshalJSON(data []byte) error {
	type plain wireCase
	return object(data, (*plain)(c), []string{"id", "request", "method", "auth", "arguments", "expect"})
}

// auth is who a case's request is sent as.
type auth string

func (a *auth) UnmarshalJSON(data []byte) error {
	var text string
	if err := strict(data, &text); err != nil {
		return err
	}
	switch text {
	case "bearer", "guest", "none":
		*a = auth(text)
		return nil
	default:
		return fmt.Errorf("unknown auth `%s`: a case is sent as bearer, guest or none", text)
	}
}

// client is the client a case asks for, sending through a recorder.
func (a auth) client(recorder *runtime.Recorder) (*api.Client, error) {
	switch a {
	case "bearer":
		return splicewire.New(baseURL, splicewire.WithToken(token), splicewire.WithHTTPClient(recorder))
	case "guest":
		return splicewire.NewGuest(baseURL, guestToken, splicewire.WithHTTPClient(recorder))
	default:
		return splicewire.New(baseURL, splicewire.WithHTTPClient(recorder))
	}
}

// expect is the request the PHP client put on the wire for a case.
type expect struct {
	Method  string  `json:"method"`
	Path    string  `json:"path"`
	Query   []pair  `json:"query"`
	Headers headers `json:"headers"`
	Body    body    `json:"body"`
}

func (e *expect) UnmarshalJSON(data []byte) error {
	type plain expect
	return object(data, (*plain)(e), []string{"method", "path", "query", "headers", "body"})
}

// differences is how a sent request differs from the recorded one. Empty when it does not.
func (e expect) differences(sent runtime.Recorded) []string {
	var differences []string

	if sent.Method() != e.Method {
		differences = append(differences, differs("method", sent.Method(), e.Method))
	}

	if sent.Path() != e.Path {
		differences = append(differences, differs("path", sent.Path(), e.Path))
	}

	// The pairs are compared as a multiset: their order is not part of the contract.
	var ours []pair
	for _, written := range sent.Query() {
		ours = append(ours, pair{name: written.Name, value: written.Value})
	}
	ours, theirs := sorted(ours), sorted(e.Query)
	if !samePairs(ours, theirs) {
		differences = append(differences, differs("query", pairs(ours), pairs(theirs)))
	}

	for _, name := range compared {
		ours, sending := "none", sent.HasHeader(name)
		if sending {
			ours = header(name, sent.Header(name))
		}
		theirs, recording := "none", false
		if value, ok := e.Headers[name]; ok {
			theirs, recording = header(name, value), true
		}
		if sending != recording || ours != theirs {
			differences = append(differences, differs("header "+name, ours, theirs))
		}
	}

	for _, name := range e.Headers.names() {
		if !isCompared(name) {
			differences = append(differences, fmt.Sprintf("the case records the header %s, which is not compared", name))
			break
		}
	}

	if ours := bodySent(sent); !e.Body.is(ours) {
		differences = append(differences, differs("body", ours.String(), e.Body.String()))
	}

	return differences
}

// pair is one query argument, by its decoded name and value. The corpus writes it as a list of
// the two.
type pair struct {
	name  string
	value string
}

func (p *pair) UnmarshalJSON(data []byte) error {
	var written []*string
	if err := strict(data, &written); err != nil {
		return err
	}
	if len(written) != 2 || written[0] == nil || written[1] == nil {
		return errors.New("a query pair is a list of a name and a value, both strings")
	}
	p.name, p.value = *written[0], *written[1]
	return nil
}

// sorted is the pairs in name order, and in value order under one name. The list given is left
// as it was.
func sorted(given []pair) []pair {
	ordered := append([]pair(nil), given...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].name != ordered[j].name {
			return ordered[i].name < ordered[j].name
		}
		return ordered[i].value < ordered[j].value
	})
	return ordered
}

func samePairs(ours, theirs []pair) bool {
	if len(ours) != len(theirs) {
		return false
	}
	for at := range ours {
		if ours[at] != theirs[at] {
			return false
		}
	}
	return true
}

// pairs is a list of pairs as a failure shows it.
func pairs(given []pair) string {
	if len(given) == 0 {
		return "none"
	}
	written := make([]string, 0, len(given))
	for _, one := range given {
		written = append(written, one.name+"="+one.value)
	}
	return strings.Join(written, "&")
}

// headers is the headers a case records, by name.
type headers map[string]string

func (h *headers) UnmarshalJSON(data []byte) error {
	var written map[string]*string
	if err := strict(data, &written); err != nil {
		return err
	}
	*h = headers{}
	for name, value := range written {
		if value == nil {
			return fmt.Errorf("the header `%s` is null", name)
		}
		(*h)[name] = *value
	}
	return nil
}

// names is the names of the recorded headers, in order.
func (h headers) names() []string {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func isCompared(name string) bool {
	for _, one := range compared {
		if one == name {
			return true
		}
	}
	return false
}

// header is a header as it is compared: content-type by its media type alone, every other by its
// whole value.
func header(name, value string) string {
	if name != "content-type" {
		return value
	}
	mediaType, _, _ := strings.Cut(value, ";")
	return strings.ToLower(strings.TrimSpace(mediaType))
}

// body is a body: as the corpus writes one, or as the bytes of a sent request read.
type body struct {
	// kind is none, json or multipart. Bytes that were sent and read as none of the three have a
	// kind of their own, which says what they are and is no body the corpus can record.
	kind string
	// json is the decoded value of a JSON body, its numbers kept as they were written.
	json any
	// parts is the parts of a multipart body, in order.
	parts []piece
}

// piece is one part of a multipart body. A part with a file name is the file.
type piece struct {
	Name     string  `json:"name"`
	Filename *string `json:"filename"`
	Content  string  `json:"content"`
}

func (p *piece) UnmarshalJSON(data []byte) error {
	type plain piece
	return object(data, (*plain)(p), []string{"name", "content"}, "filename")
}

func (b *body) UnmarshalJSON(data []byte) error {
	var tagged struct {
		Kind *string `json:"kind"`
	}
	if err := json.Unmarshal(data, &tagged); err != nil {
		return err
	}
	if tagged.Kind == nil {
		return errors.New("a body has no `kind`")
	}

	switch *tagged.Kind {
	case "none":
		var written struct {
			Kind string `json:"kind"`
		}
		if err := object(data, &written, []string{"kind"}); err != nil {
			return err
		}
		*b = body{kind: "none"}
	case "json":
		// The value may be null, which is a JSON body like any other, so it is read on its own.
		var written struct {
			Kind string          `json:"kind"`
			JSON json.RawMessage `json:"json"`
		}
		if err := object(data, &written, []string{"kind"}, "json"); err != nil {
			return err
		}
		if written.JSON == nil {
			return errors.New("missing field `json`")
		}
		var value any
		if err := strict(written.JSON, &value); err != nil {
			return err
		}
		*b = body{kind: "json", json: value}
	case "multipart":
		var written struct {
			Kind  string  `json:"kind"`
			Parts []piece `json:"parts"`
		}
		if err := object(data, &written, []string{"kind", "parts"}); err != nil {
			return err
		}
		*b = body{kind: "multipart", parts: written.Parts}
	default:
		return fmt.Errorf("unknown body kind `%s`: a body is none, json or multipart", *tagged.Kind)
	}
	return nil
}

// bodySent reads the body of a sent request from its bytes, as the content type sent with them
// says to. The client's own account of what it built is not asked.
func bodySent(sent runtime.Recorded) body {
	if !sent.HasHeader("content-type") {
		if len(sent.Body) == 0 {
			return body{kind: "none"}
		}
		return body{kind: fmt.Sprintf("%d bytes with no content type", len(sent.Body))}
	}

	written := sent.Header("content-type")
	mediaType, parameters, err := mime.ParseMediaType(written)
	if err != nil {
		return body{kind: fmt.Sprintf("a body of the content type %q, which is not a media type", written)}
	}

	switch mediaType {
	case "application/json":
		var value any
		if err := strict(sent.Body, &value); err != nil {
			return body{kind: fmt.Sprintf("bytes that are not JSON (%v)", err)}
		}
		return body{kind: "json", json: value}
	case "multipart/form-data":
		parts, err := partsSent(sent.Body, parameters["boundary"])
		if err != nil {
			return body{kind: fmt.Sprintf("bytes that are not a multipart body (%v)", err)}
		}
		return body{kind: "multipart", parts: parts}
	default:
		return body{kind: "a body of the content type " + mediaType}
	}
}

// partsSent reads the parts of a multipart body from its bytes. A part's name and file name are
// read as they are written between the quotes of its Content-Disposition header.
func partsSent(sent []byte, boundary string) ([]piece, error) {
	if boundary == "" {
		return nil, errors.New("the content type names no boundary")
	}

	parts := []piece{}
	reader := multipart.NewReader(bytes.NewReader(sent), boundary)
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}

		_, parameters, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil {
			return nil, fmt.Errorf("a part's Content-Disposition was not read: %v", err)
		}
		name, named := parameters["name"]
		if !named {
			return nil, errors.New("a part has no name")
		}
		content, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}

		read := piece{Name: name, Content: string(content)}
		if filename, ok := parameters["filename"]; ok {
			read.Filename = &filename
		}
		parts = append(parts, read)
	}
}

// is says whether a sent body is this one: JSON by decoded value, the parts of a multipart body
// in order.
func (b body) is(sent body) bool {
	switch {
	case b.kind != sent.kind:
		return false
	case b.kind == "json":
		return same(sent.json, b.json)
	case b.kind == "multipart":
		if len(b.parts) != len(sent.parts) {
			return false
		}
		for at, theirs := range b.parts {
			if !theirs.is(sent.parts[at]) {
				return false
			}
		}
		return true
	default:
		return b.kind == "none"
	}
}

func (p piece) is(sent piece) bool {
	if p.Name != sent.Name || p.Content != sent.Content {
		return false
	}
	if p.Filename == nil || sent.Filename == nil {
		return p.Filename == nil && sent.Filename == nil
	}
	return *p.Filename == *sent.Filename
}

// String is a body as a failure shows it.
func (b body) String() string {
	switch b.kind {
	case "json":
		written, err := runtime.Encode(b.json)
		if err != nil {
			return "json that cannot be written"
		}
		return "json " + string(written)
	case "multipart":
		written := make([]string, 0, len(b.parts))
		for _, part := range b.parts {
			written = append(written, part.String())
		}
		return "multipart [" + strings.Join(written, ", ") + "]"
	default:
		return b.kind
	}
}

func (p piece) String() string {
	if p.Filename == nil {
		return fmt.Sprintf("%s=%q", p.Name, p.Content)
	}
	return fmt.Sprintf("%s=%q as the file %q", p.Name, p.Content, *p.Filename)
}

// same says whether two decoded JSON values are the same: numbers by value and exactly, the
// members of an object in any order.
func same(ours, theirs any) bool {
	switch theirs := theirs.(type) {
	case json.Number:
		ours, ok := ours.(json.Number)
		return ok && sameNumber(ours, theirs)
	case []any:
		ours, ok := ours.([]any)
		if !ok || len(ours) != len(theirs) {
			return false
		}
		for at := range theirs {
			if !same(ours[at], theirs[at]) {
				return false
			}
		}
		return true
	case map[string]any:
		ours, ok := ours.(map[string]any)
		if !ok || len(ours) != len(theirs) {
			return false
		}
		for name, theirs := range theirs {
			ours, ok := ours[name]
			if !ok || !same(ours, theirs) {
				return false
			}
		}
		return true
	default:
		// A string, a boolean or null. Go compares the two only when they are of one type.
		return ours == theirs
	}
}

// sameNumber says whether two numbers are one number. They are compared by what they are worth,
// exactly: 2, 2.0 and 2e0 are one number, and 9007199254740993 is not 9007199254740992.0. No
// number is read as a float64 on the way, so none is rounded. A text that is not a JSON number
// is the same as nothing.
func sameNumber(ours, theirs json.Number) bool {
	a, readOurs := worth(ours)
	b, readTheirs := worth(theirs)
	return readOurs && readTheirs && a.digits.Cmp(b.digits) == 0 && a.exponent.Cmp(b.exponent) == 0
}

// decimal is what a JSON number is worth: digits × 10^exponent, where digits is a whole number
// that does not end in a zero. A number has one such pair however it is spelled, and zero is
// 0 × 10^0 with or without a sign.
type decimal struct {
	digits   *big.Int
	exponent *big.Int
}

// worth reads a JSON number as a decimal. It moves the point and drops the zeros in the text and
// only adds to the exponent, so nothing is ever raised to it: a number spelled 1e999999999 costs
// what its text costs, and no exponent makes this allocate past the length of what was written.
func worth(number json.Number) (decimal, bool) {
	text := number.String()
	if !isNumber(text) {
		return decimal{}, false
	}

	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")

	exponent := new(big.Int)
	if at := strings.IndexAny(text, "eE"); at >= 0 {
		if _, ok := exponent.SetString(text[at+1:], 10); !ok {
			return decimal{}, false
		}
		text = text[:at]
	}

	whole, fraction, _ := strings.Cut(text, ".")
	exponent.Sub(exponent, big.NewInt(int64(len(fraction))))
	written := strings.TrimLeft(whole+fraction, "0")
	kept := strings.TrimRight(written, "0")
	if kept == "" {
		return decimal{digits: new(big.Int), exponent: new(big.Int)}, true
	}
	exponent.Add(exponent, big.NewInt(int64(len(written)-len(kept))))

	digits, ok := new(big.Int).SetString(kept, 10)
	if !ok {
		return decimal{}, false
	}
	if negative {
		digits.Neg(digits)
	}
	return decimal{digits: digits, exponent: exponent}, true
}

// isNumber says whether a text is one JSON number and nothing else.
func isNumber(text string) bool {
	if text == "" {
		return false
	}
	first, last := text[0], text[len(text)-1]
	return (first == '-' || (first >= '0' && first <= '9')) && last >= '0' && last <= '9' && json.Valid([]byte(text))
}

func differs(what, ours, theirs string) string {
	return fmt.Sprintf("%s: sent %s; the PHP client sent %s", what, ours, theirs)
}

// strict reads one JSON value and nothing after it. A struct refuses a key it does not name, and
// a number read into an untyped value is kept as it was written.
func strict(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("there is more after the value")
	}
	return nil
}

// object reads a JSON object into a struct whose keys are the ones named: each of required has
// to be there and hold a value, and each of optional may be left out or null. Any other key is
// refused, in whatever case it is written: encoding/json alone would read Kind as kind, and would
// read a key that is missing, or null, as the zero value.
func object(data []byte, into any, required []string, optional ...string) error {
	var members map[string]json.RawMessage
	if err := strict(data, &members); err != nil {
		return err
	}
	if members == nil {
		return errors.New("null where an object has to be")
	}

	for _, name := range required {
		value, ok := members[name]
		if !ok {
			return fmt.Errorf("missing field `%s`", name)
		}
		if isNull(value) {
			return fmt.Errorf("the field `%s` is null", name)
		}
	}

	known := append(append([]string(nil), required...), optional...)
	var unknown []string
	for name := range members {
		named := false
		for _, one := range known {
			named = named || one == name
		}
		if !named {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("unknown field `%s`, expected one of `%s`", unknown[0], strings.Join(known, "`, `"))
	}

	return strict(data, into)
}

func isNull(value json.RawMessage) bool {
	return string(bytes.TrimSpace(value)) == "null"
}
