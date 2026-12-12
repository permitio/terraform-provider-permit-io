package common

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	permitErrors "github.com/permitio/permit-golang/pkg/errors"
	"github.com/permitio/permit-golang/pkg/openapi"
)

// ErrNotFound is wrapped by the errors the provider makes itself when a lookup
// finds no object, such as a list of role assignments without the one it reads.
var ErrNotFound = errors.New("not found")

// APIStatusError is a failed response to a request the provider sends itself,
// through apiclient, instead of through the SDK. NewAPIStatusError is the only way
// to make one outside this package, so its body never holds a credential. One with
// status 404 matches ErrNotFound with errors.Is.
type APIStatusError struct {
	statusCode int
	body       string
}

// NewAPIStatusError returns the error of a response with this status and body to a
// request the provider sent with apiKey. It holds body with its credentials
// redacted by RedactCredentials, as the SDK redacts the body of its own errors, so
// the error's text has no credential wherever it is printed.
func NewAPIStatusError(statusCode int, body []byte, apiKey string) *APIStatusError {
	return &APIStatusError{statusCode: statusCode, body: RedactCredentials(string(body), apiKey)}
}

// Error gives the status and the body of a failed response. For a status below
// 300, which the provider's request did not expect, it gives only the status: the
// body of a successful response is the object itself, which can hold private data
// besides credentials, so it is never shown, as APIErrorDetail never shows it.
func (e *APIStatusError) Error() string {
	if e.statusCode < http.StatusMultipleChoices {
		return strings.TrimSpace(fmt.Sprintf("API request answered with unexpected status %d %s",
			e.statusCode, http.StatusText(e.statusCode)))
	}
	return fmt.Sprintf("API request failed with status %d: %s", e.statusCode, e.body)
}

// StatusCode returns the HTTP status code of the response.
func (e *APIStatusError) StatusCode() int {
	return e.statusCode
}

// Is reports whether target is ErrNotFound and the response's status is 404.
func (e *APIStatusError) Is(target error) bool {
	return target == ErrNotFound && e.statusCode == http.StatusNotFound
}

// IsNotFoundErr reports whether err says the Permit API has no such object. It
// decides from the error's type and status code, never from its message, so an
// error that only mentions "not found", such as a missing API token, does not count.
// It recognises:
//   - the SDK's PermitError with the NotFound error code, which the SDK returns
//     for a 404 on most calls;
//   - the SDK's GenericOpenAPIError for a 404, which calls such as
//     ResourceAttributes.Delete return unwrapped, with the response's status line as
//     the message and no status code field;
//   - an error that wraps ErrNotFound, which an APIStatusError with status 404
//     matches.
func IsNotFoundErr(err error) bool {
	if errors.Is(err, ErrNotFound) {
		return true
	}
	var permitErr permitErrors.PermitError
	if errors.As(err, &permitErr) {
		return permitErr.ErrorCode == permitErrors.NotFound
	}
	var openAPIErr *openapi.GenericOpenAPIError
	if errors.As(err, &openAPIErr) {
		return statusLineCode(openAPIErr.Error()) == http.StatusNotFound
	}
	return false
}

// statusLineCode returns the status code at the start of an HTTP status line such
// as "404 Not Found", or 0 when the line does not start with one.
func statusLineCode(statusLine string) int {
	code, _, _ := strings.Cut(statusLine, " ")
	number, err := strconv.Atoi(code)
	if err != nil {
		return 0
	}
	return number
}

// maxMessageLength is the most bytes of an API response that APIErrorDetail shows.
const maxMessageLength = 1000

// APIErrorDetail returns the detail of the diagnostic for err, the error of an
// operation such as "create" on the objectType object with this key, for example:
//
//	Unable to create resource "docs": 409 Conflict: A resource with this key already exists
//
// When err is, or wraps, an error response of the Permit API, the detail gives the
// response's HTTP status and the message in its body, or the body itself when it
// has no message, cut to maxMessageLength bytes. For any other error, including one
// about a successful response, such as a body the SDK cannot decode, the detail
// ends with err's text. Both the body and the detail are redacted as
// RedactCredentials redacts them, of the API key of every provider configuration
// that AddRedactedAPIKey added, whichever error they come from: the SDK's, the
// generated client's that ResourceAttributes returns, or an APIStatusError.
// Request headers are never read. An empty key is left out.
func APIErrorDetail(operation, objectType, key string, err error) string {
	object := objectType
	if key != "" {
		object = fmt.Sprintf("%s %q", objectType, key)
	}
	return fmt.Sprintf("Unable to %s %s: %s", operation, object, describeError(err))
}

// describeError returns err's text, with the status and body of the API response
// in place of the SDK's text when err has a failed response. A response with a
// status below 300 succeeded, and its body is the object itself, which may hold
// secrets such as a proxy config's credentials, so it is never shown.
func describeError(err error) string {
	if err == nil {
		return "unknown error"
	}
	apiKeys := providerAPIKeys()
	status, body, apiErrText := findAPIResponse(err)
	if status < http.StatusMultipleChoices {
		return redactCredentials(err.Error(), apiKeys)
	}
	// Keep the context that the provider's own wrapping put in front of the API error.
	prefix, wrapped := strings.CutSuffix(err.Error(), apiErrText)
	if !wrapped {
		prefix = ""
	}
	text := fmt.Sprintf("%s%d %s", prefix, status, http.StatusText(status))
	// The body is redacted before its message is taken out of it, since the JSON
	// keys that name credentials are gone from the message.
	if message := apiMessage(redactCredentials(body, apiKeys)); message != "" {
		text += ": " + message
	}
	return redactCredentials(text, apiKeys)
}

// findAPIResponse returns the HTTP status and body of the API response in err's
// chain and the text of the error that holds them, or a zero status when err has
// no response.
func findAPIResponse(err error) (status int, body, apiErrText string) {
	var permitErr permitErrors.PermitError
	if errors.As(err, &permitErr) {
		return permitErr.StatusCode, permitErr.ResponseBody, permitErr.Error()
	}
	var statusErr *APIStatusError
	if errors.As(err, &statusErr) {
		return statusErr.statusCode, statusErr.body, statusErr.Error()
	}
	var openAPIErr *openapi.GenericOpenAPIError
	if errors.As(err, &openAPIErr) {
		return statusLineCode(openAPIErr.Error()), string(openAPIErr.Body()), openAPIErr.Error()
	}
	return 0, "", ""
}

// apiMessage returns the message of an API error body: the "message" of the
// Permit API's error details, the "detail" of a validation error, or else the
// whole body. A body that is a JSON document is shown as bodyDocument gives it,
// and one that only looks like a JSON document is not shown at all, since
// redaction by field name could not read it.
func apiMessage(body string) string {
	body = strings.TrimSpace(body)
	if !json.Valid([]byte(body)) {
		if strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[") {
			return ""
		}
		return shorten(body)
	}
	var fields struct {
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	if json.Unmarshal([]byte(body), &fields) == nil {
		if fields.Message != "" {
			return shorten(fields.Message)
		}
		if detail := validationDetail(fields.Detail); detail != "" {
			return shorten(detail)
		}
	}
	return shorten(bodyDocument(body))
}

// bodyDocument returns the JSON document body decoded and encoded again, compact,
// without its members named "input" at any depth, where a validation error echoes
// the value it rejected, which can be a header value or a private key. Decoding
// also drops the earlier of two members with the same name and removes JSON
// escapes, so an API key written with escapes is plain text that the caller's
// redaction finds. It returns "" when body cannot be decoded or encoded.
func bodyDocument(body string) string {
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.UseNumber()
	var document any
	if decoder.Decode(&document) != nil {
		return ""
	}
	encoded, err := encodeJSON(withoutInputs(document))
	if err != nil {
		return ""
	}
	return encoded
}

// withoutInputs returns value with every object member named "input" removed, at
// any depth.
func withoutInputs(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		delete(typed, "input")
		for name, item := range typed {
			typed[name] = withoutInputs(item)
		}
	case []any:
		for i, item := range typed {
			typed[i] = withoutInputs(item)
		}
	}
	return value
}

// validationDetail returns the "detail" of a validation error body, which is a
// string, an object with a message, or a list of problems, each with a field's
// location and a message. A list is returned as "location: message" pairs.
func validationDetail(detail json.RawMessage) string {
	var text string
	if json.Unmarshal(detail, &text) == nil {
		return text
	}
	var object struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(detail, &object) == nil {
		return object.Message
	}
	var problems []struct {
		Loc []any  `json:"loc"`
		Msg string `json:"msg"`
	}
	if json.Unmarshal(detail, &problems) != nil {
		return ""
	}
	described := make([]string, 0, len(problems))
	for _, problem := range problems {
		location := make([]string, 0, len(problem.Loc))
		for _, part := range problem.Loc {
			location = append(location, fmt.Sprint(part))
		}
		described = append(described, strings.Join(location, ".")+": "+problem.Msg)
	}
	return strings.Join(described, "; ")
}

// shorten cuts text to maxMessageLength bytes without splitting a character.
func shorten(text string) string {
	if len(text) <= maxMessageLength {
		return text
	}
	cut := maxMessageLength
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "... (truncated)"
}

// AddReplaceOnlyUpdateError adds the error that Update reports for an objectType
// resource whose every attribute forces replacement. Terraform plans a
// replacement for any change to such a resource and never calls its Update, so
// reaching it is a provider bug.
func AddReplaceOnlyUpdateError(diags *diag.Diagnostics, objectType string) {
	diags.AddError(
		"Unable to update "+objectType,
		fmt.Sprintf("A %s cannot be updated in place; all attributes force replacement. "+
			"Please report this issue to the provider developers.", objectType),
	)
}
