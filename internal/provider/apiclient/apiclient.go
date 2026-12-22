// Package apiclient sends the requests that the provider builds itself, instead of
// calling the SDK, to the Permit API: requests the SDK has no call for, refuses or
// sends with another body, and requests whose answer or pages the provider reads in
// its own way. Every such request goes through Client.Do, so each one is authorized,
// encoded and decoded the same way, and fails with the same redacted errors.
package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// Config is the provider's connection to the Permit API, as its Configure resolved
// it for the SDK client.
type Config struct {
	// HTTPClient sends the requests, with the provider's retries, User-Agent and
	// timeout.
	HTTPClient *http.Client
	// URL is the API's base URL: a scheme and a host, without a trailing "/".
	URL string
	// Key is the API key, which every request carries and every error redacts.
	Key string
	// OrganizationID is the ID of the organization of the API key's scope.
	OrganizationID string
	// ProjectID and EnvironmentID are the IDs of the project and environment that
	// the provider manages: those of the API key's scope, or those its project and
	// environment arguments name. Each is empty when the provider has none, which a
	// project-level or organization-level key allows.
	ProjectID     string
	EnvironmentID string
}

// Client sends requests to the Permit API through the provider's connection.
type Client struct {
	config Config
}

// New returns a client that sends its requests through config.
func New(config Config) *Client {
	return &Client{config: config}
}

// OrganizationID returns the ID of the organization of the API key's scope.
func (c *Client) OrganizationID() string {
	return c.config.OrganizationID
}

// ProjectID returns the ID of the project that the provider manages, or "" when
// the provider has none.
func (c *Client) ProjectID() string {
	return c.config.ProjectID
}

// EnvironmentID returns the ID of the environment that the client's requests work
// in, or "" when the provider has none.
func (c *Client) EnvironmentID() string {
	return c.config.EnvironmentID
}

// SchemaURL returns the URL of segments under /v2/schema in the provider's project
// and environment, with each segment escaped as one path segment.
func (c *Client) SchemaURL(segments ...string) string {
	return c.scopedURL("schema", segments)
}

// FactsURL returns the URL of segments under /v2/facts in the provider's project
// and environment, with each segment escaped as one path segment.
func (c *Client) FactsURL(segments ...string) string {
	return c.scopedURL("facts", segments)
}

// ElementsURL returns the URL of segments under /v2/elements in the provider's
// project and environment, with each segment escaped as one path segment.
func (c *Client) ElementsURL(segments ...string) string {
	return c.scopedURL("elements", segments)
}

// EnvironmentFactsURL returns the URL of segments under /v2/facts in the project
// and environment that project and environment name, each by key or ID, with each
// segment escaped as one path segment. Unlike FactsURL, which works in the
// provider's own project and environment, it works in the ones a resource's own
// arguments give.
func (c *Client) EnvironmentFactsURL(project, environment string, segments ...string) string {
	return c.config.URL + "/v2/facts" +
		joinSegments(append([]string{project, environment}, segments...))
}

// ProjectsURL returns the URL of segments under /v2/projects, with each segment
// escaped as one path segment. The project is not added: it is the first segment
// of a URL that needs one.
func (c *Client) ProjectsURL(segments ...string) string {
	return c.config.URL + "/v2/projects" + joinSegments(segments)
}

// APIKeysURL returns the URL of segments under /v2/api-key, with each segment
// escaped as one path segment.
func (c *Client) APIKeysURL(segments ...string) string {
	return c.config.URL + "/v2/api-key" + joinSegments(segments)
}

// scopedURL returns the URL of segments under /v2/<area>/<project>/<environment>.
func (c *Client) scopedURL(area string, segments []string) string {
	return c.config.URL + "/v2/" + area +
		joinSegments(append([]string{c.config.ProjectID, c.config.EnvironmentID}, segments...))
}

// joinSegments returns segments, each escaped and preceded by "/". url.PathEscape
// leaves "." and "..", which would make a dot segment of a key such as "..", so
// those two are percent-encoded.
func joinSegments(segments []string) string {
	var joined strings.Builder
	for _, segment := range segments {
		switch segment {
		case ".":
			joined.WriteString("/%2E")
		case "..":
			joined.WriteString("/%2E%2E")
		default:
			joined.WriteString("/" + url.PathEscape(segment))
		}
	}
	return joined.String()
}

// Do sends a request with method to requestURL and decodes the answer into out.
//
// A non-nil body is encoded as JSON and sent with the JSON content type; it can
// hold explicit nulls, such as a nil pointer field without omitempty or a nil
// value in a map, which the API reads as "clear this field". Every request carries
// the API key in its Authorization header.
//
// An answer with a status other than 2xx fails with a *common.APIStatusError that
// holds the answer's body with its credentials redacted; for 404 the error also
// matches common.ErrNotFound with errors.Is. Any other failure says which step
// failed. A 2xx answer is decoded into out, unless out is nil.
//
// Do does not send a request whose path has a "." or ".." segment, such as the
// path of an object whose key is "..": a server or proxy that resolves such
// segments would send it to another path, such as that of the object's parent.
func (c *Client) Do(ctx context.Context, method, requestURL string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding the body of the %s request: %w", method, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, requestURL, reader)
	if err != nil {
		return fmt.Errorf("creating the %s request: %w", method, err)
	}
	for _, segment := range strings.Split(req.URL.Path, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("creating the %s request to %s: the provider cannot send "+
				"the key or ID %q as a segment of a URL path, since servers and proxies "+
				"can read it as a step to another path. Use another key, or manage this "+
				"object outside Terraform", method, req.URL.Path, segment)
		}
	}
	req.Header.Set("Authorization", "Bearer "+c.config.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.config.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("sending the request: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading the answer to %s %s: %w", method, req.URL.Path, err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return common.NewAPIStatusError(resp.StatusCode, respBody, c.config.Key)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return decodeError(method, req.URL.Path, err)
	}
	return nil
}

// decodeError returns the error of decoding the answer to method path, which
// failed with err. The body can hold secrets, and a type error quotes a number
// that does not fit its field, so for a type error only the field and its type are
// given. Other errors quote at most one character of the body, or the text of a
// field that its own type cannot parse, such as a time.
func decodeError(method, path string, err error) error {
	var typeErr *json.UnmarshalTypeError
	if !errors.As(err, &typeErr) {
		return fmt.Errorf("decoding the answer to %s %s: %w", method, path, err)
	}
	if typeErr.Field == "" {
		return fmt.Errorf("decoding the answer to %s %s: the answer is not a %v", method,
			path, typeErr.Type)
	}
	return fmt.Errorf("decoding the answer to %s %s: the field %q is not a %v", method, path,
		typeErr.Field, typeErr.Type)
}
