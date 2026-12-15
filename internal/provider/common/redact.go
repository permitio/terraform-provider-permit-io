package common

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// The rules of RedactCredentials are those that the SDK applies to the text and
// ResponseBody of its own errors. The SDK keeps them in an internal package, which
// the provider cannot import, so TestRedactCredentialsMatchesTheSDK compares the
// two on every body the tests know.

// redactedMarker replaces each credential that RedactCredentials removes. The SDK
// puts the same marker in its errors, so a diagnostic shows one marker whichever of
// the two removed a credential.
const redactedMarker = "[REDACTED]"

// minAPIKeyLength is the length the API key must have before RedactCredentials
// replaces it wherever it appears, so that a short placeholder key, such as one in
// a test, does not replace unrelated text. Permit API keys are much longer. Values
// that start with permit_key_ are replaced whatever their length.
const minAPIKeyLength = 16

// maxJSONDepth is the deepest nesting of JSON objects and arrays that
// RedactCredentials decodes. Text nested deeper is replaced as a whole, so it is
// never shown with its credentials in it.
const maxJSONDepth = 1000

// permitKeyPattern matches a Permit API key.
var permitKeyPattern = regexp.MustCompile(`permit_key_[A-Za-z0-9_-]+`)

// credentialNames are compared with the end of a JSON key after the key is
// lowercased and its '-' and '_' characters are removed, so "client_secret",
// "auth_secret", "access_token", "X-API-Key" and "Set-Cookie" all name a
// credential. A bare "key" does not: it would match names such as "resource_key".
var credentialNames = []string{
	"secret", "token", "apikey", "password", "passwd", "pwd", "authorization", "secretkey",
	"privatekey", "accesskey", "credential", "credentials", "cookie",
}

var nameSeparators = strings.NewReplacer("-", "", "_", "")

// isCredentialName reports whether a JSON key names a credential.
func isCredentialName(name string) bool {
	normalized := strings.ToLower(nameSeparators.Replace(name))
	for _, credentialName := range credentialNames {
		if strings.HasSuffix(normalized, credentialName) {
			return true
		}
	}
	return false
}

// RedactCredentials returns text, such as an error or the body of an API response,
// with each credential in it replaced by [REDACTED], the way the SDK redacts its
// own errors:
//   - apiKey, when it has at least 16 characters, and every value that starts with
//     permit_key_ are replaced wherever they appear;
//   - in each JSON document that text starts with, every non-empty string and
//     every number under a key that names a credential, such as secret,
//     auth_secret, token, password or Authorization, is replaced at any depth: the
//     value itself, or each one inside an object or array. So are apiKey and the
//     permit_key_ values written with JSON escapes, in strings and object keys.
//
// A document in which something is replaced, or that has a key naming a
// credential, is encoded again, compact and with the keys of each object sorted;
// any other document, and any text after the documents, keeps its bytes. Text
// with objects or arrays nested more than 1000 deep is replaced as a whole.
func RedactCredentials(text, apiKey string) string {
	return redactCredentials(text, []string{apiKey})
}

// redactCredentials is RedactCredentials with each of apiKeys in place of apiKey.
func redactCredentials(text string, apiKeys []string) string {
	if nestedDeeperThan(text, maxJSONDepth) {
		return redactedMarker
	}
	redacted, ok := redactJSONDocuments(redactKeys(text, apiKeys), apiKeys)
	if !ok {
		return redactedMarker
	}
	return redacted
}

// redactedAPIKeys are the API keys of every provider configuration in this
// process, which APIErrorDetail redacts from the errors of every resource, such as
// the SDK's errors that carry no request. Terraform runs each provider
// configuration in its own plugin process, except when the provider is
// reattached, as in the offline tests and in debugging, where one process
// configures the provider several times. A key is never removed, so an error is
// redacted of its own configuration's key whichever configuration came last.
var redactedAPIKeys struct {
	sync.Mutex
	keys []string
}

// AddRedactedAPIKey adds apiKey to the keys that APIErrorDetail redacts. The
// provider's Configure calls it with the provider's API key.
func AddRedactedAPIKey(apiKey string) {
	redactedAPIKeys.Lock()
	defer redactedAPIKeys.Unlock()
	redactedAPIKeys.keys = withKey(redactedAPIKeys.keys, apiKey)
}

// withKey returns keys with apiKey appended, unless apiKey is empty or already in
// keys.
func withKey(keys []string, apiKey string) []string {
	if apiKey == "" || slices.Contains(keys, apiKey) {
		return keys
	}
	return append(keys, apiKey)
}

// ReplaceRedactedAPIKeys makes apiKeys the only keys that APIErrorDetail redacts
// besides permit_key_ values, and returns a function that puts back the keys it
// replaced. A test that stands in for the provider's Configure calls it, and calls
// the function when it ends, so that no later test depends on its keys.
func ReplaceRedactedAPIKeys(apiKeys ...string) (restore func()) {
	redactedAPIKeys.Lock()
	defer redactedAPIKeys.Unlock()
	previous := redactedAPIKeys.keys
	redactedAPIKeys.keys = nil
	for _, apiKey := range apiKeys {
		redactedAPIKeys.keys = withKey(redactedAPIKeys.keys, apiKey)
	}
	return func() {
		redactedAPIKeys.Lock()
		defer redactedAPIKeys.Unlock()
		redactedAPIKeys.keys = previous
	}
}

// providerAPIKeys returns the keys that AddRedactedAPIKey added.
func providerAPIKeys() []string {
	redactedAPIKeys.Lock()
	defer redactedAPIKeys.Unlock()
	return slices.Clone(redactedAPIKeys.keys)
}

// redactKeys returns text with each of apiKeys that has at least minAPIKeyLength
// characters, and every permit_key_ value, replaced by redactedMarker.
func redactKeys(text string, apiKeys []string) string {
	for _, apiKey := range apiKeys {
		if len(apiKey) >= minAPIKeyLength {
			text = strings.ReplaceAll(text, apiKey, redactedMarker)
		}
	}
	return permitKeyPattern.ReplaceAllLiteralString(text, redactedMarker)
}

// nestedDeeperThan reports whether text has more than limit objects or arrays open
// at once, counting the brackets outside JSON strings.
func nestedDeeperThan(text string, limit int) bool {
	depth := 0
	inString, escaped := false, false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case escaped:
			escaped = false
		case inString && c == '\\':
			escaped = true
		case c == '"':
			inString = !inString
		case inString:
		case c == '{' || c == '[':
			depth++
			if depth > limit {
				return true
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return false
}

// redactJSONDocuments returns text with the JSON documents at its start redacted as
// RedactCredentials describes, and the rest of text, from the first part that is
// not a JSON document, unchanged. It returns false when a redacted document cannot
// be encoded again.
func redactJSONDocuments(text string, apiKeys []string) (string, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var redacted strings.Builder
	start := 0
	for {
		var document any
		if err := decoder.Decode(&document); err != nil {
			break
		}
		end := int(decoder.InputOffset())
		segment := text[start:end]
		start = end
		document, encodeAgain := redactJSON(document, false, apiKeys)
		if !encodeAgain {
			redacted.WriteString(segment)
			continue
		}
		encoded, err := encodeJSON(document)
		if err != nil {
			// A value that encoding/json decoded always encodes again. Should that
			// ever fail, the caller hides all of text rather than show a credential.
			return "", false
		}
		redacted.WriteString(segment[:len(segment)-len(strings.TrimLeft(segment, " \t\r\n"))])
		redacted.WriteString(encoded)
	}
	redacted.WriteString(text[start:])
	return redacted.String(), true
}

// encodeJSON encodes document compactly, with the keys of each object sorted and
// without escaping HTML characters.
func encodeJSON(document any) (string, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(document); err != nil {
		return "", err
	}
	return strings.TrimSuffix(encoded.String(), "\n"), nil
}

// redactJSON replaces in value the non-empty strings and the numbers that are under
// a key naming a credential, and apiKeys and permit_key_ values in the other
// strings and in object keys: redactKeys could not find those in the bytes when
// they were written with JSON escapes, which the decoder has removed.
// underCredential is true when value itself is under a key naming a credential. It
// reports whether value must be encoded again: when it replaced something, or when
// value has a key that names a credential even if its value is kept, because the
// bytes can hold an earlier duplicate of that key, with a credential, that the
// decoder dropped.
func redactJSON(value any, underCredential bool, apiKeys []string) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(typed))
		encodeAgain := false
		for name, item := range typed {
			credential := isCredentialName(name)
			item, itemEncodeAgain := redactJSON(item, underCredential || credential, apiKeys)
			redactedName := redactKeys(name, apiKeys)
			redacted[redactedName] = item
			encodeAgain = encodeAgain || itemEncodeAgain || credential || redactedName != name
		}
		return redacted, encodeAgain
	case []any:
		encodeAgain := false
		for i, item := range typed {
			redacted, itemEncodeAgain := redactJSON(item, underCredential, apiKeys)
			typed[i] = redacted
			encodeAgain = encodeAgain || itemEncodeAgain
		}
		return typed, encodeAgain
	case string:
		if underCredential && typed != "" {
			return redactedMarker, true
		}
		redacted := redactKeys(typed, apiKeys)
		return redacted, redacted != typed
	case json.Number:
		if underCredential {
			return redactedMarker, true
		}
		return typed, false
	default:
		return typed, false
	}
}
