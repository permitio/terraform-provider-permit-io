package users

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// TestEmailValidator checks which emails the validator accepts: bare addresses
// with a lowercase domain, whatever the case of the local part, and unknown and
// null values. Each rejection is one error at the attribute, and an address Permit
// would store in another form names that form.
func TestEmailValidator(t *testing.T) {
	const invalid = "Invalid user email"
	const changed = "User email Permit would change"
	tests := []struct {
		name        string
		value       types.String
		wantSummary string
		wantDetail  string
	}{
		{name: "lowercase address", value: types.StringValue("jane@example.com")},
		{name: "local part in mixed case", value: types.StringValue("Jane.Doe+ci@example.com")},
		{name: "subdomain and digits", value: types.StringValue("ci-1@mail-2.example.org")},
		{name: "Unicode domain", value: types.StringValue("jane@bücher.example")},
		{name: "unknown", value: types.StringUnknown()},
		{name: "null", value: types.StringNull()},
		{
			name: "uppercase domain", value: types.StringValue("Jane@Example.COM"),
			wantSummary: changed,
			wantDetail: `Permit stores the email "Jane@Example.COM" as "Jane@example.com", ` +
				`without a display name or spaces around the address and with the domain in ` +
				`lowercase, so the state would never match the configuration. Set email to ` +
				`"Jane@example.com".`,
		},
		{
			name: "spaces around the address", value: types.StringValue(" jane@example.com\n"),
			wantSummary: changed, wantDetail: `Set email to "jane@example.com".`,
		},
		{
			name: "display name", value: types.StringValue("Jane Doe <jane@Example.com>"),
			wantSummary: changed, wantDetail: `Set email to "jane@example.com".`,
		},
		{
			name: "empty", value: types.StringValue(""), wantSummary: invalid,
			wantDetail: `email must be an email address, such as jane@example.com, not "".`,
		},
		{
			name: "no at sign", value: types.StringValue("jane.example.com"),
			wantSummary: invalid, wantDetail: `not "jane.example.com".`,
		},
		{
			name: "no local part", value: types.StringValue("@example.com"),
			wantSummary: invalid, wantDetail: `not "@example.com".`,
		},
		{
			name: "domain of one label", value: types.StringValue("jane@localhost"),
			wantSummary: invalid, wantDetail: `not "jane@localhost".`,
		},
		{
			name: "empty domain label", value: types.StringValue("jane@example..com"),
			wantSummary: invalid, wantDetail: `not "jane@example..com".`,
		},
		{
			name: "domain ending in a dot", value: types.StringValue("jane@example.com."),
			wantSummary: invalid, wantDetail: `not "jane@example.com.".`,
		},
		{
			name: "two at signs", value: types.StringValue("jane@doe@example.com"),
			wantSummary: invalid, wantDetail: `not "jane@doe@example.com".`,
		},
		{
			name: "space in the local part", value: types.StringValue("jane doe@example.com"),
			wantSummary: invalid, wantDetail: `not "jane doe@example.com".`,
		},
		{
			name: "quoted local part", value: types.StringValue(`"jane"@example.com`),
			wantSummary: invalid, wantDetail: `not "\"jane\"@example.com".`,
		},
		{
			name:        "ASCII form of a Unicode domain",
			value:       types.StringValue("jane@mail.XN--bcher-kva.example"),
			wantSummary: invalid,
			wantDetail: `The domain of the email "jane@mail.XN--bcher-kva.example" is in its ` +
				`ASCII (xn--) form, which Permit stores in its Unicode form. Write the domain ` +
				`in Unicode.`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := validator.StringRequest{Path: path.Root("email"), ConfigValue: test.value}
			var response validator.StringResponse

			emailValidator{}.ValidateString(t.Context(), request, &response)

			if test.wantSummary == "" {
				if response.Diagnostics.HasError() {
					t.Errorf("%s was rejected: %v", test.value, response.Diagnostics)
				}
				return
			}
			if response.Diagnostics.ErrorsCount() != 1 {
				t.Fatalf("%s gave %d errors, want 1: %v", test.value,
					response.Diagnostics.ErrorsCount(), response.Diagnostics)
			}
			got := response.Diagnostics.Errors()[0]
			if got.Summary() != test.wantSummary || !strings.HasSuffix(got.Detail(), test.wantDetail) {
				t.Errorf("the error for %s is %q: %q, want %q and a detail ending %q",
					test.value, got.Summary(), got.Detail(), test.wantSummary, test.wantDetail)
			}
			withPath, ok := got.(interface{ Path() path.Path })
			if !ok || !withPath.Path().Equal(path.Root("email")) {
				t.Errorf("the error for %s is not at the attribute email: %v", test.value, got)
			}
		})
	}
}

// TestEmailValidatorDescription checks the description the schema golden file and
// the docs show for the validator.
func TestEmailValidatorDescription(t *testing.T) {
	v := emailValidator{}
	want := "value must be a bare email address with a lowercase domain"
	for name, got := range map[string]string{
		"Description":         v.Description(t.Context()),
		"MarkdownDescription": v.MarkdownDescription(t.Context()),
	} {
		if got != want {
			t.Errorf("%s() = %q, want %q", name, got, want)
		}
	}
}
