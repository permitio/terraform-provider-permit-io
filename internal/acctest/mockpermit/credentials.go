package mockpermit

// CredentialsBody is an error answer of the API that echoes credentials, as an
// answer about a proxy config's secret and auth headers could: APIKey, a
// permit_key_ value, and values under keys that name credentials at several depths,
// next to values that are not credentials. It has no message, so an error that
// shows the answer shows all of it.
const CredentialsBody = `{"error_code":"INVALID_PROXY_CONFIG","key":"billing",` +
	`"note":"sent with ` + APIKey + ` and permit_key_FAKEleaked0123",` +
	`"secret":"bearer-s3cr3t-value",` +
	`"auth_secret":{"username":"basic-us3r-name","password":"basic-p4ssw0rd"},` +
	`"headers":{"Authorization":"Bearer h34der-t0ken","X-Api-Key":"h34der-k3y",` +
	`"Accept":"application/json"},` +
	`"mapping_rules":[{"url":"https://billing.example.com",` +
	`"headers":{"Cookie":"session=c00kie"}}],` +
	`"token":"t0ken-value","password":12345678}`

// RedactedCredentialsBody is CredentialsBody as the SDK and the provider redact it
// for a request sent with APIKey: every credential is [REDACTED], and the answer is
// encoded again, compact and with the keys of each object sorted.
const RedactedCredentialsBody = `{"auth_secret":{"password":"[REDACTED]",` +
	`"username":"[REDACTED]"},"error_code":"INVALID_PROXY_CONFIG",` +
	`"headers":{"Accept":"application/json","Authorization":"[REDACTED]",` +
	`"X-Api-Key":"[REDACTED]"},"key":"billing",` +
	`"mapping_rules":[{"headers":{"Cookie":"[REDACTED]"},` +
	`"url":"https://billing.example.com"}],` +
	`"note":"sent with [REDACTED] and [REDACTED]",` +
	`"password":"[REDACTED]","secret":"[REDACTED]","token":"[REDACTED]"}`

// Credentials are the credentials in CredentialsBody, which no error may show.
var Credentials = []string{
	APIKey, "permit_key_FAKEleaked0123", "bearer-s3cr3t-value", "basic-us3r-name",
	"basic-p4ssw0rd", "h34der-t0ken", "h34der-k3y", "session=c00kie", "t0ken-value", "12345678",
}
