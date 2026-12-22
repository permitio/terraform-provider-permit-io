package common

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestIsNotFoundErr checks that IsNotFoundErr decides from the error's type and
// status code. Several errors that are not a 404 say "not found" in their message,
// so a helper that matches the message fails this test.
func TestIsNotFoundErr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"SDK 404", sdkError(t, http.StatusNotFound), true},
		{"SDK 404, wrapped", fmt.Errorf("x: %w", sdkError(t, http.StatusNotFound)), true},
		{"SDK 403", sdkError(t, http.StatusForbidden), false},
		{"SDK 422", sdkError(t, http.StatusUnprocessableEntity), false},
		{"SDK 500", sdkError(t, http.StatusInternalServerError), false},
		{
			"SDK non-404 status with a not found message",
			sdkErrorWithBody(t, http.StatusUnprocessableEntity,
				`{"message":"parent not found"}`),
			false,
		},
		{"HTTP 404", &APIStatusError{statusCode: http.StatusNotFound, body: "{}"}, true},
		{
			"HTTP 404, wrapped",
			fmt.Errorf("list roles: %w", &APIStatusError{statusCode: http.StatusNotFound}),
			true,
		},
		{
			"HTTP 500 with a not found body",
			&APIStatusError{statusCode: http.StatusInternalServerError, body: "group not found"},
			false,
		},
		{"lookup miss", fmt.Errorf("role assignment %w", ErrNotFound), true},
		{"message only", errors.New("API token not found - configure api_key"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNotFoundErr(tt.err); got != tt.want {
				t.Errorf("IsNotFoundErr(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestNotFoundErrorMessages checks the messages the provider shows for the errors
// it makes itself.
func TestNotFoundErrorMessages(t *testing.T) {
	if got, want := ErrNotFound.Error(), "not found"; got != want {
		t.Errorf("ErrNotFound = %q, want %q", got, want)
	}
	statusErr := &APIStatusError{statusCode: http.StatusConflict, body: `{"detail":"exists"}`}
	if got, want := statusErr.Error(),
		`API request failed with status 409: {"detail":"exists"}`; got != want {
		t.Errorf("APIStatusError = %q, want %q", got, want)
	}
}

// TestAPIErrorDetail checks that a diagnostic names the operation, the object, the
// HTTP status and the API's message, keeps the provider's own context, and never
// shows an API key.
func TestAPIErrorDetail(t *testing.T) {
	const prefix = `Unable to create resource "docs": `
	// The cut at maxMessageLength falls inside a two-byte character.
	longBody := "a" + strings.Repeat("é", maxMessageLength)
	connectionError := sdkConnectionError(t)
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			"SDK 409 with the API's error details",
			sdkErrorWithBody(t, http.StatusConflict,
				`{"error_code":"DUPLICATE_ENTITY","title":"Conflict",`+
					`"message":"A resource with this key already exists"}`),
			prefix + "409 Conflict: A resource with this key already exists",
		},
		{
			"SDK 400",
			sdkErrorWithBody(t, http.StatusBadRequest, `{"message":"Invalid condition"}`),
			prefix + "400 Bad Request: Invalid condition",
		},
		{
			"SDK 422 validation problems",
			sdkErrorWithBody(t, http.StatusUnprocessableEntity,
				`{"detail":[{"loc":["body","key"],"msg":"field required","type":"missing"},`+
					`{"loc":["body","actions",0],"msg":"not a dict","type":"type_error"}]}`),
			prefix + "422 Unprocessable Entity: body.key: field required; " +
				"body.actions.0: not a dict",
		},
		{
			"SDK 403 with a detail string",
			sdkErrorWithBody(t, http.StatusForbidden, `{"detail":"Environment is locked"}`),
			prefix + "403 Forbidden: Environment is locked",
		},
		{
			"SDK 429 with no body",
			sdkErrorWithBody(t, http.StatusTooManyRequests, ""),
			prefix + "429 Too Many Requests",
		},
		{
			"SDK 500 with a plain-text body",
			sdkErrorWithBody(t, http.StatusInternalServerError, "upstream timed out\n"),
			prefix + "500 Internal Server Error: upstream timed out",
		},
		{
			"SDK error details with an empty message",
			sdkErrorWithBody(t, http.StatusConflict,
				`{"error_code":"DUPLICATE_ENTITY","message":""}`),
			prefix + `409 Conflict: {"error_code":"DUPLICATE_ENTITY","message":""}`,
		},
		{
			"SDK error wrapped with the provider's context",
			fmt.Errorf("getting target role docs/viewer: %w",
				sdkErrorWithBody(t, http.StatusNotFound, `{"message":"Role not found"}`)),
			prefix + "getting target role docs/viewer: 404 Not Found: Role not found",
		},
		{
			"HTTP 409 from the provider's own request",
			fmt.Errorf("assign: %w", &APIStatusError{
				statusCode: http.StatusConflict, body: `{"message":"Already assigned"}`,
			}),
			prefix + "assign: 409 Conflict: Already assigned",
		},
		{
			"SDK connection error without a response",
			connectionError,
			prefix + connectionError.Error(),
		},
		{
			"provider error",
			fmt.Errorf("role assignment %w", ErrNotFound),
			prefix + "role assignment not found",
		},
		{
			"API key in the body of an SDK error",
			sdkErrorWithBody(t, http.StatusUnauthorized,
				`{"message":"Bad key permit_key_AbC123-x_y for this environment"}`),
			prefix + "401 Unauthorized: Bad key [REDACTED] for this environment",
		},
		// The SDK makes no error for the provider's own requests, so the provider
		// redacts these.
		{
			"API key in the body of the provider's own request",
			&APIStatusError{
				statusCode: http.StatusUnauthorized,
				body:       `{"message":"Bad key permit_key_AbC123-x_y for this environment"}`,
			},
			prefix + "401 Unauthorized: Bad key [REDACTED] for this environment",
		},
		{
			"long body",
			sdkErrorWithBody(t, http.StatusBadRequest, longBody),
			prefix + "400 Bad Request: " + longBody[:maxMessageLength-1] + "... (truncated)",
		},
		{
			"SDK 422 with a body longer than the SDK keeps",
			sdkErrorWithBody(t, http.StatusUnprocessableEntity,
				`{"detail":[{"loc":["body","key"],"msg":"field required","input":"`+
					strings.Repeat("x", 9<<10)+`"}]}`),
			prefix + "422 Unprocessable Entity: body.key: field required",
		},
		{
			"API key in the message of a body longer than the SDK keeps",
			sdkErrorWithBody(t, http.StatusUnauthorized,
				`{"id":"`+strings.Repeat("x", 9<<10)+
					`","message":"Bad key permit_key_AbC123-x_y for this environment"}`),
			prefix + "401 Unauthorized: Bad key [REDACTED] for this environment",
		},
		{"nil error", nil, prefix + "unknown error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := APIErrorDetail("create", "resource", "docs", tt.err); got != tt.want {
				t.Errorf("APIErrorDetail(%v) =\n%q, want\n%q", tt.err, got, tt.want)
			}
		})
	}

	got := APIErrorDetail("read", "role assignment", "", errors.New("boom"))
	if want := "Unable to read role assignment: boom"; got != want {
		t.Errorf("APIErrorDetail without a key = %q, want %q", got, want)
	}
}

// TestAPIErrorDetailRedactsCredentials gives APIErrorDetail the same answer full
// of credentials in each kind of error the provider shows, and checks that every
// one is redacted the same way: the provider's API key, permit_key_ values and the
// values under keys that name credentials, with the answer encoded again, compact
// and with sorted keys. Only the SDK's error for a request that carried the API key
// comes redacted already.
func TestAPIErrorDetailRedactsCredentials(t *testing.T) {
	useProviderAPIKey(t, mockpermit.APIKey)
	const prefix = `Unable to update proxy config "billing": `
	body := mockpermit.CredentialsBody
	redacted := "400 Bad Request: " + mockpermit.RedactedCredentialsBody
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			"SDK error for a request that carried the API key",
			sdkErrorForRequest(t, http.StatusBadRequest, body, mockpermit.APIKey),
			prefix + redacted,
		},
		{
			"SDK error without the request, so without the API key",
			sdkErrorWithBody(t, http.StatusBadRequest, body),
			prefix + redacted,
		},
		{
			"error of the provider's own request",
			NewAPIStatusError(http.StatusBadRequest, []byte(body), mockpermit.APIKey),
			prefix + redacted,
		},
		{
			"error of the provider's own request that holds the body it got",
			&APIStatusError{statusCode: http.StatusBadRequest, body: body},
			prefix + redacted,
		},
		{
			"error of the provider's own request, wrapped with the provider's context",
			fmt.Errorf(`list roles of group "developers" (page 1): %w`,
				&APIStatusError{statusCode: http.StatusBadRequest, body: body}),
			prefix + `list roles of group "developers" (page 1): ` + redacted,
		},
		{
			"provider's context that holds API keys",
			fmt.Errorf("role %s of permit_key_FAKEcontext01: %w", mockpermit.APIKey,
				sdkErrorWithBody(t, http.StatusBadRequest, body)),
			prefix + "role [REDACTED] of [REDACTED]: " + redacted,
		},
		{
			"error without a response",
			fmt.Errorf("sending the request with %s: %w", mockpermit.APIKey,
				errors.New("permit_key_FAKEsent0123 was refused")),
			prefix + "sending the request with [REDACTED]: [REDACTED] was refused",
		},
		{
			"error of a successful response to the provider's own request",
			NewAPIStatusError(http.StatusCreated, []byte(body), mockpermit.APIKey),
			prefix + "API request answered with unexpected status 201 Created",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := APIErrorDetail("update", "proxy config", "billing", tt.err)
			if got != tt.want {
				t.Errorf("APIErrorDetail =\n%q, want\n%q", got, tt.want)
			}
		})
	}
}

// TestAPIErrorDetailHidesValuesInBodiesWithoutAMessage gives APIErrorDetail error
// bodies that have no message and no validation detail of the usual shape, each
// holding a value that must not be shown: a submitted value that the API echoes
// under "input", a credential in a document that is not valid JSON, or an API key
// written with a JSON escape in a member that a later duplicate replaces. The body
// is shown, if at all, as the decoded document, compact and without "input".
func TestAPIErrorDetailHidesValuesInBodiesWithoutAMessage(t *testing.T) {
	useProviderAPIKey(t, fakeKey)
	const value = "h34der-v4lue"
	escapedKey := jsonEscaped(fakeKey, "f")
	escapedPermitKey := jsonEscaped("permit_key_FAKEdup0123", "p")
	const status = "422 Unprocessable Entity"
	tests := []struct {
		name, body, want string
	}{
		{
			"input in a detail object",
			`{"detail":{"input":"` + value + `"}}`,
			status + `: {"detail":{}}`,
		},
		{
			"message of a detail object",
			`{"detail":{"message":"Header value is not allowed","input":"` + value + `"}}`,
			status + ": Header value is not allowed",
		},
		{
			"input in a problem whose message is not a string",
			`{"detail":[{"loc":["body","secret","X-Custom"],"msg":1,"input":"` + value + `"}]}`,
			status + `: {"detail":[{"loc":["body","secret","X-Custom"],"msg":1}]}`,
		},
		{
			"input in a problem whose location is not a list",
			`{"detail":[{"loc":"body.secret","msg":"bad","input":"` + value + `"}]}`,
			status + `: {"detail":[{"loc":"body.secret","msg":"bad"}]}`,
		},
		{"truncated document", `{"secret": "` + value + `"`, status},
		{"document with a trailing comma", `{"secret": "` + value + `",}`, status},
		{
			"escaped API key in a duplicate member",
			`{"note":"` + escapedKey + `","note":"x"}`,
			status + `: {"note":"x"}`,
		},
		{
			"escaped permit_key_ value in a duplicate member inside a list",
			`[{"note":"` + escapedPermitKey + `","note":"x"}]`,
			status + `: [{"note":"x"}]`,
		},
		{"plain text", "upstream answered " + fakeKey, status + ": upstream answered [REDACTED]"},
	}

	for _, tt := range tests {
		for _, kind := range []struct {
			name string
			err  error
		}{
			{"SDK", sdkErrorWithBody(t, http.StatusUnprocessableEntity, tt.body)},
			{"own request", NewAPIStatusError(http.StatusUnprocessableEntity,
				[]byte(tt.body), fakeKey)},
		} {
			t.Run(tt.name+"/"+kind.name, func(t *testing.T) {
				got := APIErrorDetail("update", "proxy config", "billing", kind.err)
				want := `Unable to update proxy config "billing": ` + tt.want
				if got != want {
					t.Errorf("APIErrorDetail =\n%q, want\n%q", got, want)
				}
				for _, hidden := range []string{value, escapedKey, escapedPermitKey} {
					if strings.Contains(got, hidden) {
						t.Errorf("APIErrorDetail shows %q: %q", hidden, got)
					}
				}
			})
		}
	}
}

// TestNewAPIStatusErrorRedactsCredentials checks that the error of the provider's
// own request holds no credential, so its text shows none wherever it is printed.
func TestNewAPIStatusErrorRedactsCredentials(t *testing.T) {
	err := NewAPIStatusError(http.StatusBadRequest, []byte(mockpermit.CredentialsBody),
		mockpermit.APIKey)

	want := "API request failed with status 400: " + mockpermit.RedactedCredentialsBody
	if got := err.Error(); got != want {
		t.Errorf("NewAPIStatusError().Error() =\n%q, want\n%q", got, want)
	}
}

// TestAPIStatusErrorHidesSuccessfulResponseBodies checks that the error of a
// successful response that the provider's own request did not expect gives only
// the status, never the body, which is the object itself, even when the error holds
// the body, and that so does the diagnostic made of it.
func TestAPIStatusErrorHidesSuccessfulResponseBodies(t *testing.T) {
	body := mockpermit.CredentialsBody
	tests := []struct {
		name string
		err  *APIStatusError
		want string
	}{
		{"200", NewAPIStatusError(http.StatusOK, []byte(body), mockpermit.APIKey),
			"API request answered with unexpected status 200 OK"},
		{"201", NewAPIStatusError(http.StatusCreated, []byte(body), mockpermit.APIKey),
			"API request answered with unexpected status 201 Created"},
		{"202", NewAPIStatusError(http.StatusAccepted, []byte(body), mockpermit.APIKey),
			"API request answered with unexpected status 202 Accepted"},
		{"204", NewAPIStatusError(http.StatusNoContent, []byte(body), mockpermit.APIKey),
			"API request answered with unexpected status 204 No Content"},
		{"299, which has no name", NewAPIStatusError(299, []byte(body), mockpermit.APIKey),
			"API request answered with unexpected status 299"},
		{"202 that holds the body", &APIStatusError{statusCode: http.StatusAccepted, body: body},
			"API request answered with unexpected status 202 Accepted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
			detail := APIErrorDetail("create", "group resource instance role assignment",
				"developers", fmt.Errorf("assign: %w", tt.err))
			want := `Unable to create group resource instance role assignment "developers": ` +
				"assign: " + tt.want
			if detail != want {
				t.Errorf("APIErrorDetail =\n%q, want\n%q", detail, want)
			}
		})
	}
}

// useProviderAPIKey makes apiKey the only key that APIErrorDetail redacts besides
// permit_key_ values, as after the provider's Configure with apiKey, until the
// test ends.
func useProviderAPIKey(t *testing.T, apiKey string) {
	t.Helper()
	t.Cleanup(ReplaceRedactedAPIKeys(apiKey))
}

// TestAPIErrorDetailRedactsEveryProviderKey adds the API keys of two provider
// configurations, as a reattached provider process configures it once for each,
// and checks that APIErrorDetail redacts both, whichever came last, and that an
// empty key or a key added twice changes nothing.
func TestAPIErrorDetailRedactsEveryProviderKey(t *testing.T) {
	const first, second = "first-provider-api-key", "second-provider-api-key"
	useProviderAPIKey(t, first)
	AddRedactedAPIKey(second)
	AddRedactedAPIKey(first)
	AddRedactedAPIKey("")

	if got, want := providerAPIKeys(), []string{first, second}; !slices.Equal(got, want) {
		t.Errorf("redacted keys = %q, want %q", got, want)
	}
	err := fmt.Errorf("sending with %s and %s: %w", first, second,
		NewAPIStatusError(http.StatusBadRequest,
			[]byte(`{"message": "bad keys `+first+` and `+second+`"}`), ""))
	got := APIErrorDetail("read", "resource", "docs", err)
	want := `Unable to read resource "docs": sending with [REDACTED] and [REDACTED]: ` +
		"400 Bad Request: bad keys [REDACTED] and [REDACTED]"
	if got != want {
		t.Errorf("APIErrorDetail =\n%q, want\n%q", got, want)
	}
}

// TestReplaceRedactedAPIKeysRestores replaces the redacted keys with a key given
// twice and an empty one, checks that only that key is redacted, and checks that the
// function it returns puts back the keys it replaced.
func TestReplaceRedactedAPIKeysRestores(t *testing.T) {
	const before, during = "key-before-the-replace", "key-during-the-replace"
	useProviderAPIKey(t, before)

	restore := ReplaceRedactedAPIKeys(during, "", during)
	if got, want := providerAPIKeys(), []string{during}; !slices.Equal(got, want) {
		t.Errorf("redacted keys after ReplaceRedactedAPIKeys = %q, want %q", got, want)
	}
	restore()
	if got, want := providerAPIKeys(), []string{before}; !slices.Equal(got, want) {
		t.Errorf("redacted keys after restore = %q, want %q", got, want)
	}
}

// TestAPIErrorDetailHidesSuccessfulResponses answers a request with a 200 whose
// body the SDK cannot decode and holds a secret and private data, and checks that
// the detail gives the decode error, not the status and the body.
func TestAPIErrorDetailHidesSuccessfulResponses(t *testing.T) {
	const (
		secret  = "Bearer s3cr3t-t0ken"
		private = "private billing note"
	)
	err := sdkCall(t, http.StatusOK,
		`{"key": 5, "secret": "`+secret+`", "description": "`+private+`"}`, "sdk-test-key")
	if err == nil {
		t.Fatal("the SDK made no error for a 200 response it cannot decode")
	}

	got := APIErrorDetail("read", "tenant", "billing", err)
	// A successful response has no status and body for the detail to show, so the
	// detail ends with the SDK's decode error itself, after the operation and the
	// object. Showing it is what keeps the detail from going silent on these errors.
	if want := `Unable to read tenant "billing": ` + err.Error(); got != want {
		t.Errorf("APIErrorDetail =\n%q, want\n%q", got, want)
	}
	for _, hidden := range []string{secret, private, "200 OK"} {
		if strings.Contains(got, hidden) {
			t.Errorf("APIErrorDetail = %q, want it without %q", got, hidden)
		}
	}
}

// notFoundBody is what the fakes answer every error with, so that each error's
// message says "not found" whatever its status.
const notFoundBody = `{"error_code":"NOT_FOUND","message":"object not found"}`

// sdkError returns the error the SDK makes for a response with this status, the
// way its API calls do.
func sdkError(t *testing.T, status int) error {
	t.Helper()
	return sdkErrorWithBody(t, status, notFoundBody)
}

// sdkErrorWithBody returns the error the SDK makes for a response with this status
// and body to a request sent with a key that the body does not hold.
func sdkErrorWithBody(t *testing.T, status int, body string) error {
	t.Helper()
	return sdkErrorForRequest(t, status, body, "sdk-test-key")
}

// sdkErrorForRequest returns the *permit.Error the SDK makes for a response with
// this status and body to a request sent with apiKey.
func sdkErrorForRequest(t *testing.T, status int, body, apiKey string) error {
	t.Helper()
	err := sdkCall(t, status, body, apiKey)
	var permitErr *permit.Error
	if !errors.As(err, &permitErr) || permitErr.StatusCode != status {
		t.Fatalf("status %d: got error %v (%T), want a *permit.Error with that status",
			status, err, err)
	}
	return err
}

// sdkCall sends a tenant read, with apiKey, to a server that answers it with this
// status and body, and returns the SDK's error, or nil.
func sdkCall(t *testing.T, status int, body, apiKey string) error {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	return tenantReadError(t, server.URL, apiKey)
}

// sdkConnectionError returns the SDK's error for a request to a server that is gone.
func sdkConnectionError(t *testing.T) error {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	err := tenantReadError(t, url, "sdk-test-key")
	if err == nil {
		t.Fatal("the SDK made no error for a request to a server that is gone")
	}
	return err
}

// tenantReadError reads a tenant with an SDK client for the API at apiURL, which
// sends each request once, and returns the call's error.
func tenantReadError(t *testing.T, apiURL, apiKey string) error {
	t.Helper()
	client, err := permit.New(permit.WithAPIKey(apiKey), permit.WithAPIURL(apiURL),
		permit.WithPDPURL("http://localhost:7766"), permit.WithScope("proj", "env"),
		permit.WithRetry(permit.RetryPolicy{}))
	if err != nil {
		t.Fatalf("permit.New: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	_, err = client.Tenants.Get(context.Background(), "tenant")
	return err
}
