package runtime

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// Scalar is a value with one spelling in a path, a query string or a multipart part: a string as
// written, an integer in decimal, a boolean as 1 or 0, a float in its shortest form (1.0 is 1). A
// generated enum is a named string or a named int64, and is sent as the value the API declares.
type Scalar interface {
	~string | ~int | ~int64 | ~float64 | ~bool
}

// wire is the value as it is written into a path, a query string or a multipart part.
func wire[T Scalar](value T) string {
	written := reflect.ValueOf(value)
	switch written.Kind() {
	case reflect.String:
		return written.String()
	case reflect.Int, reflect.Int64:
		return strconv.FormatInt(written.Int(), 10)
	case reflect.Float64:
		return strconv.FormatFloat(written.Float(), 'f', -1, 64)
	default:
		// A boolean: Scalar admits no other kind.
		if written.Bool() {
			return "1"
		}
		return "0"
	}
}

// PathSegment is a path argument, percent-encoded as one path segment.
//
// An empty value, "." and ".." are refused: a URL parser drops or resolves them, so the request
// would reach a different path from the one the method names.
func PathSegment[T Scalar](value T) (string, error) {
	written := wire(value)
	if written == "" || written == "." || written == ".." {
		return "", configError("a path argument cannot be %q: it would not be sent as one path segment", written)
	}
	return percentEncode(written), nil
}

// Bind fixes an optional argument to the value a method binds.
//
// An unset argument takes the bound value. One the caller set to the same value keeps it. One the
// caller set to another value is a configuration error, so a method never sends something other
// than what it is named for.
func Bind[T comparable](name string, field **T, value T) error {
	if *field != nil && **field != value {
		return configError("%s is fixed by this method and was set to another value", name)
	}
	*field = &value
	return nil
}

// BindRequired checks a required argument against the value a method binds.
//
// The caller always gives a required argument, so it has to be the bound value. Any other value
// is a configuration error.
func BindRequired[T comparable](name string, field, value T) error {
	if field != value {
		return configError("%s is fixed by this method and was set to another value", name)
	}
	return nil
}

// Ptr is a pointer to a copy of a value. An optional argument is a pointer, and Go before 1.26 has
// no expression for a pointer to a constant: Limit: runtime.Ptr[int64](10).
func Ptr[T any](value T) *T {
	return &value
}

// percentEncode encodes every byte but the unreserved characters of RFC 3986.
func percentEncode(value string) string {
	const hex = "0123456789ABCDEF"
	var encoded strings.Builder
	encoded.Grow(len(value))
	for index := 0; index < len(value); index++ {
		octet := value[index]
		switch {
		case octet >= 'A' && octet <= 'Z', octet >= 'a' && octet <= 'z', octet >= '0' && octet <= '9',
			octet == '-', octet == '.', octet == '_', octet == '~':
			encoded.WriteByte(octet)
		default:
			encoded.WriteByte('%')
			encoded.WriteByte(hex[octet>>4])
			encoded.WriteByte(hex[octet&0x0F])
		}
	}
	return encoded.String()
}

// Encode is a value as the JSON text a body holds: the characters <, > and & are written as they
// are, where [json.Marshal] would write an escape for each.
//
// A generated record that writes its own JSON calls it, so a record inside a body is the same
// bytes as any other member. [Decode] reads what it writes.
func Encode(value any) ([]byte, error) {
	return toJSON(value)
}

// toJSON is an argument as JSON text, for a body.
func toJSON(value any) (json.RawMessage, error) {
	var written bytes.Buffer
	encoder := json.NewEncoder(&written)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, configError("an argument could not be written as JSON: %v", err)
	}
	return bytes.TrimRight(written.Bytes(), "\n"), nil
}

// unsetJSON is the unset value of an argument, given as JSON text.
func unsetJSON(text string) (json.RawMessage, error) {
	if !json.Valid([]byte(text)) {
		return nil, configError("the unset value %s is not JSON", text)
	}
	return json.RawMessage(text), nil
}

// isUnset says whether an argument was left unset: nil, or a nil pointer, list or map.
func isUnset(value any) bool {
	if value == nil {
		return true
	}
	held := reflect.ValueOf(value)
	switch held.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return held.IsNil()
	default:
		return false
	}
}
