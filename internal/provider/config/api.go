// Package config holds the provider's connection to the Permit API, for the
// resources that send their own HTTP requests instead of calling the SDK.
package config

import "net/http"

// API is the provider's connection to the Permit API, as its Configure resolved it
// for the SDK client: the HTTP client, with the provider's retries, User-Agent and
// timeout, the base URL and API key, and the IDs of the project and environment
// that the API key's scope names. Configure fails for an API key whose scope does
// not name both, so neither ID is empty. Configure hands it to the resources in
// common.ProviderData.
type API struct {
	HTTPClient    *http.Client
	URL           string
	Key           string
	ProjectID     string
	EnvironmentID string
}
