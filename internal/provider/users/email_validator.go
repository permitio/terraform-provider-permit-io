package users

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// emailForm matches a bare email address: a local part, an @ and a domain of at
// least two labels, none of which holds a space, a backslash or one of
// @ < > " ( ) [ ] , ; :. Quoted local parts are not accepted, since Permit stores
// them in another form. It is a shape check; Permit's own check is stricter.
var emailForm = regexp.MustCompile(
	`^[^\s@<>"()\[\],;:\\]+@[^\s@<>"()\[\],;:\\.]+(\.[^\s@<>"()\[\],;:\\.]+)+$`)

// displayNameForm matches an address written with a display name, such as
// "Jane Doe <jane@example.com>", and captures the address.
var displayNameForm = regexp.MustCompile(`^[^<>]*<([^<>]*)>\s*$`)

// emailValidator rejects an email that is not an address, and an address Permit
// stores in another form than the one it is sent in, which would make the state
// differ from the configuration after every apply. Permit drops a display name and
// the spaces around the address, and lowercases the domain. Unknown and null values
// pass. It checks the form of the address only: Permit applies its own rules at
// apply, such as no two dots in a row and a local part of at most 64 characters,
// and answers 422 to an address that breaks them.
type emailValidator struct{}

func (emailValidator) Description(context.Context) string {
	return "value must be a bare email address with a lowercase domain"
}

func (v emailValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (emailValidator) ValidateString(
	_ context.Context, request validator.StringRequest, response *validator.StringResponse,
) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}
	value := request.ConfigValue.ValueString()
	address := value
	if match := displayNameForm.FindStringSubmatch(value); match != nil {
		address = match[1]
	}
	address = strings.TrimSpace(address)
	if !emailForm.MatchString(address) {
		response.Diagnostics.AddAttributeError(request.Path, "Invalid user email",
			fmt.Sprintf("email must be an email address, such as jane@example.com, not %q.",
				value))
		return
	}
	at := strings.LastIndex(address, "@")
	local, domain := address[:at], address[at+1:]
	for label := range strings.SplitSeq(domain, ".") {
		if strings.HasPrefix(strings.ToLower(label), "xn--") {
			response.Diagnostics.AddAttributeError(request.Path, "Invalid user email",
				fmt.Sprintf("The domain of the email %q is in its ASCII (xn--) form, which "+
					"Permit stores in its Unicode form. Write the domain in Unicode.", value))
			return
		}
	}
	stored := local + "@" + strings.ToLower(domain)
	if stored != value {
		response.Diagnostics.AddAttributeError(request.Path, "User email Permit would change",
			fmt.Sprintf("Permit stores the email %q as %q, without a display name or "+
				"spaces around the address and with the domain in lowercase, so the "+
				"state would never match the configuration. Set email to %q.",
				value, stored, stored))
	}
}
