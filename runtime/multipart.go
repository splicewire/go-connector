package runtime

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
)

// File is a file to upload. It carries its own file name.
type File struct {
	// Name is the file name the API is told.
	Name string
	// Content is the file's bytes.
	Content []byte
	// ContentType is the media type, when the caller knows it. Without one the part is sent as
	// application/octet-stream.
	ContentType string
}

// BodyPart is one part of a multipart body.
type BodyPart struct {
	// Name is the part's name. A list is several parts with the same name.
	Name string
	// FileName is the file name of a file part.
	FileName string
	// ContentType is the media type of a file part. A part that holds a scalar has none.
	ContentType string
	// Content is the part's bytes.
	Content []byte
}

// boundary is a boundary that occurs in no part. It is the first free name in a fixed series, so
// the same parts always encode to the same bytes.
func boundary(parts []BodyPart) string {
	for attempt := 0; ; attempt++ {
		candidate := fmt.Sprintf("splicewire-boundary-%04d", attempt)
		if !taken(parts, candidate) {
			return candidate
		}
	}
}

func taken(parts []BodyPart, candidate string) bool {
	needle := []byte(candidate)
	for _, part := range parts {
		if bytes.Contains(part.Content, needle) ||
			strings.Contains(part.Name, candidate) ||
			strings.Contains(part.FileName, candidate) ||
			strings.Contains(part.ContentType, candidate) {
			return true
		}
	}
	return false
}

// encodeParts is the parts as a multipart/form-data body.
func encodeParts(parts []BodyPart, boundary string) []byte {
	var body bytes.Buffer
	for _, part := range parts {
		body.WriteString("--" + boundary + "\r\n")
		body.WriteString(`Content-Disposition: form-data; name="` + quoted(part.Name) + `"`)
		if part.ContentType != "" {
			body.WriteString(`; filename="` + quoted(part.FileName) + `"`)
			body.WriteString("\r\nContent-Type: " + oneLine(part.ContentType))
		}
		body.WriteString("\r\n\r\n")
		body.Write(part.Content)
		body.WriteString("\r\n")
	}
	body.WriteString("--" + boundary + "--\r\n")
	return body.Bytes()
}

// quoted is a name or a file name as it is written between the quotes of a Content-Disposition
// header: the three characters that would end the value are percent-encoded, as browsers do.
func quoted(value string) string {
	return strings.NewReplacer(`"`, "%22", "\r", "%0D", "\n", "%0A").Replace(value)
}

// oneLine is a header value with its control characters dropped, so it cannot start a new header
// line.
func oneLine(value string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return -1
		}
		return character
	}, value)
}
