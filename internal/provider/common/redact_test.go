package common

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	permitErrors "github.com/permitio/permit-golang/pkg/errors"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// fakeKey is a configured API key long enough to be replaced wherever it appears.
const fakeKey = "fake-api-key-0123456789"

// jsonEscaped returns s with each of the characters in chars written as a
// six-character JSON unicode escape, which a JSON decoder reads as the character.
func jsonEscaped(s, chars string) string {
	var escaped strings.Builder
	for _, r := range s {
		if strings.ContainsRune(chars, r) {
			fmt.Fprintf(&escaped, "%cu%04x", '\\', r)
			continue
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}

// sdkRedacted returns body as the SDK redacts the ResponseBody of the error it
// makes for a response to a request sent with apiKey.
func sdkRedacted(body, apiKey string) string {
	response := &http.Response{
		StatusCode: http.StatusBadRequest,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    &http.Request{Header: http.Header{"Authorization": {"Bearer " + apiKey}}},
	}
	return permitErrors.NewPermitError("bad request", permitErrors.UnexpectedError,
		permitErrors.API_ERROR, response).ResponseBody
}

// redactionCase is a text and API key, and the text as RedactCredentials and the
// SDK redact it.
type redactionCase struct {
	name, text, apiKey, want string
}

// redactionCases are the cases of the SDK's own tests of its redaction, and
// mockpermit's credentials body.
var redactionCases = []redactionCase{
	{name: "the API key wherever it appears", text: "a " + fakeKey + " b " + fakeKey,
		apiKey: fakeKey, want: "a [REDACTED] b [REDACTED]"},
	{name: "permit_key_ values", text: "x permit_key_FAKEab9-_z, y", want: "x [REDACTED], y"},
	{name: "permit_key_ with nothing after it is kept", text: "permit_key_ prefix",
		want: "permit_key_ prefix"},
	{name: "an empty API key is ignored", text: "abc", want: "abc"},
	{name: "an API key shorter than 16 characters is not replaced as text",
		text: "kk akka k permit_key_FAKEshort", apiKey: "k", want: "kk akka k [REDACTED]"},
	{name: "an API key of 16 characters is replaced", text: "x 0123456789abcdef y",
		apiKey: "0123456789abcdef", want: "x [REDACTED] y"},
	{name: "empty text", apiKey: fakeKey, want: ""},
	{
		name: "values under credential keys at any depth",
		text: `{"z":1,"secret":"s1","auth":{"Password":"p1","nested":[{"x_token":"t1"}]},` +
			`"api_key":12345,"headers":{"Authorization":["Bearer t2",7,null,true]},` +
			`"Set-Cookie":"c1","aws_secret_access_key":"a1","ok":"v"}`,
		want: `{"Set-Cookie":"[REDACTED]","api_key":"[REDACTED]",` +
			`"auth":{"Password":"[REDACTED]","nested":[{"x_token":"[REDACTED]"}]},` +
			`"aws_secret_access_key":"[REDACTED]",` +
			`"headers":{"Authorization":["[REDACTED]","[REDACTED]",null,true]},` +
			`"ok":"v","secret":"[REDACTED]","z":1}`,
	},
	{
		name: "an object under a credential key",
		text: `{"secret":{"X-Api":"v","n":{"deep":"d"}},"key":"pc"}`,
		want: `{"key":"pc","secret":{"X-Api":"[REDACTED]","n":{"deep":"[REDACTED]"}}}`,
	},
	{name: "a top-level array", text: `[{"token":"t"},{"name":"n"}]`,
		want: `[{"token":"[REDACTED]"},{"name":"n"}]`},
	{
		name: "numbers and HTML characters are kept",
		text: `{"token":"t","big":9007199254740993,"html":"<a&b>"}`,
		want: `{"big":9007199254740993,"html":"<a&b>","token":"[REDACTED]"}`,
	},
	{
		name: "a body without credential keys keeps its bytes",
		text: "{ \"detail\" : \"x\",\n \"token_type\": \"bearer\", \"resource_key\": \"r\" }",
		want: "{ \"detail\" : \"x\",\n \"token_type\": \"bearer\", \"resource_key\": \"r\" }",
	},
	{
		name: "a body with an empty value under a credential key is encoded again",
		text: "{ \"detail\" : \"x\", \"empty_secret\": \"\" }",
		want: `{"detail":"x","empty_secret":""}`,
	},
	{name: "a duplicate credential key does not keep the earlier value",
		text: `{"token":"dup-secret-1","token":""}`, want: `{"token":""}`},
	{
		name:   "the API key and permit keys in JSON",
		text:   `{"detail":"bad ` + fakeKey + ` permit_key_FAKEzz9","token":"` + fakeKey + `"}`,
		apiKey: fakeKey,
		want:   `{"detail":"bad [REDACTED] [REDACTED]","token":"[REDACTED]"}`,
	},
	{
		name:   "the API key in a body without credential keys keeps the other bytes",
		text:   "{ \"detail\" : \"bad " + fakeKey + " permit_key_FAKEkeep\" }",
		apiKey: fakeKey,
		want:   "{ \"detail\" : \"bad [REDACTED] [REDACTED]\" }",
	},
	{
		name: "a permit key written with JSON escapes",
		text: `{"detail":"bad ` + jsonEscaped("permit_key_FAKEescaped01", "p_") + `"}`,
		want: `{"detail":"bad [REDACTED]"}`,
	},
	{
		name:   "the API key written with JSON escapes",
		text:   `{"detail":"bad ` + jsonEscaped(fakeKey, "-") + `"}`,
		apiKey: fakeKey,
		want:   `{"detail":"bad [REDACTED]"}`,
	},
	{name: "a permit key in an object key",
		text: `{"` + jsonEscaped("permit_key_FAKEname01", "_") + `":1}`, want: `{"[REDACTED]":1}`},
	{
		name:   "not JSON",
		text:   `<html>secret: s1 ` + fakeKey + ` permit_key_FAKEhtml</html>`,
		apiKey: fakeKey,
		want:   `<html>secret: s1 [REDACTED] [REDACTED]</html>`,
	},
	{name: "JSON followed by text", text: `{"token":"t"} trailing ` + fakeKey, apiKey: fakeKey,
		want: `{"token":"[REDACTED]"} trailing [REDACTED]`},
	{name: "two JSON documents", text: `{"token":"t"}{"token":"u"}`,
		want: `{"token":"[REDACTED]"}{"token":"[REDACTED]"}`},
	{
		name: "JSON lines keep their layout and the documents without credentials",
		text: "{\"a\": 1}\n  {\"token\": \"t\"}\n{\"b\": 2}\n",
		want: "{\"a\": 1}\n  {\"token\":\"[REDACTED]\"}\n{\"b\": 2}\n",
	},
	{
		// JSON inside other text is not decoded, so only the API key and permit keys
		// are found there: the limit for text that does not start with JSON.
		name: "after text that is not JSON, only the API key and permit keys are replaced",
		text: `error: {"token":"t"} permit_key_FAKEafter`,
		want: `error: {"token":"t"} [REDACTED]`,
	},
	{name: "a short API key is not replaced as text", text: `{"detail":"k is a letter"}`,
		apiKey: "k", want: `{"detail":"k is a letter"}`},
	{name: "a JSON string", text: `"permit_key_FAKEabc"`, want: `"[REDACTED]"`},
	{name: "the credentials body of the mock API", text: mockpermit.CredentialsBody,
		apiKey: mockpermit.APIKey, want: mockpermit.RedactedCredentialsBody},
}

func TestRedactCredentials(t *testing.T) {
	for _, tt := range redactionCases {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactCredentials(tt.text, tt.apiKey); got != tt.want {
				t.Errorf("RedactCredentials(%q, %q) =\n%q, want\n%q",
					tt.text, tt.apiKey, got, tt.want)
			}
		})
	}
}

// TestRedactCredentialsMatchesTheSDK checks that every case redacts as the SDK
// redacts its own errors, so an SDK update that changes its rules fails here until
// RedactCredentials follows.
func TestRedactCredentialsMatchesTheSDK(t *testing.T) {
	for _, tt := range redactionCases {
		t.Run(tt.name, func(t *testing.T) {
			if got := sdkRedacted(tt.text, tt.apiKey); got != tt.want {
				t.Errorf("the SDK redacts %q with the API key %q to\n%q, the case wants\n%q",
					tt.text, tt.apiKey, got, tt.want)
			}
		})
	}
}

// FuzzRedactCredentialsMatchesTheSDK checks that RedactCredentials redacts any text
// as the SDK redacts the body of its errors. The SDK takes the API key from the
// request's Authorization header and trims it, so keys with surrounding spaces are
// skipped.
func FuzzRedactCredentialsMatchesTheSDK(f *testing.F) {
	for _, tt := range redactionCases {
		f.Add(tt.text, tt.apiKey)
	}
	f.Fuzz(func(t *testing.T, text, apiKey string) {
		if strings.TrimSpace(apiKey) != apiKey {
			t.Skip()
		}
		if got, want := RedactCredentials(text, apiKey), sdkRedacted(text, apiKey); got != want {
			t.Errorf("RedactCredentials(%q, %q) =\n%q, the SDK redacts it to\n%q",
				text, apiKey, got, want)
		}
	})
}

func TestCredentialNamesMatchBySuffixIgnoringCaseAndSeparators(t *testing.T) {
	credentials := []string{
		"secret", "SECRET", "client_secret", "auth_secret", "token", "Access-Token",
		"session_token", "api_key", "apikey", "X-API-Key", "password", "user_password",
		"passwd", "pwd", "db_pwd", "Authorization", "Proxy-Authorization", "secret_key",
		"secretkey", "private_key", "privatekey", "access_key", "accesskey",
		"aws_secret_access_key", "credential", "credentials", "client_credentials", "cookie",
		"Cookie", "Set-Cookie",
	}
	others := []string{
		"", "key", "detail", "token_type", "secret_name", "tokens", "auth", "password_set",
		"api_key_id", "X-Wait-Timeout", "resource_key", "tenant_key", "public_key",
		"private_key_id", "credential_type", "cookies_enabled", "headers",
	}
	for _, name := range credentials {
		if !isCredentialName(name) {
			t.Errorf("isCredentialName(%q) = false, want true", name)
		}
	}
	for _, name := range others {
		if isCredentialName(name) {
			t.Errorf("isCredentialName(%q) = true, want false", name)
		}
	}
}

func TestRedactCredentialsReplacesTextNestedTooDeepAsAWhole(t *testing.T) {
	nested := func(depth int) string {
		return strings.Repeat(`{"a":`, depth-1) + `{"token":"deep-secret-1"}` +
			strings.Repeat("}", depth-1)
	}
	brackets := func(depth int) string {
		return strings.Repeat("[", depth) + strings.Repeat("]", depth)
	}

	for name, text := range map[string]string{
		"objects":                             nested(maxJSONDepth + 1),
		"deeper than encoding/json decodes":   nested(20000),
		"arrays":                              brackets(maxJSONDepth + 1),
		"objects after text that is not JSON": "error: " + nested(maxJSONDepth+1),
	} {
		if got := RedactCredentials(text, ""); got != redactedMarker {
			t.Errorf("%s: RedactCredentials = %.80q..., want %q", name, got, redactedMarker)
		}
	}

	atLimit := RedactCredentials(nested(maxJSONDepth), "")
	if strings.Contains(atLimit, "deep-secret-1") ||
		!strings.Contains(atLimit, `{"token":"[REDACTED]"}`) {
		t.Errorf("at the limit, RedactCredentials = ...%q, want the token redacted",
			atLimit[len(atLimit)-60:])
	}
	if got := RedactCredentials(brackets(maxJSONDepth), ""); got != brackets(maxJSONDepth) {
		t.Errorf("arrays at the limit are not kept: %.80q...", got)
	}

	inString := `{"detail":"` + strings.Repeat("[", 2000) + `","token":"t"}`
	want := `{"detail":"` + strings.Repeat("[", 2000) + `","token":"[REDACTED]"}`
	if got := RedactCredentials(inString, ""); got != want {
		t.Errorf("brackets inside strings counted as nesting: RedactCredentials = %.80q...", got)
	}
}
