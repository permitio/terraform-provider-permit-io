package relationship_tuples

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// instanceForm matches a resource instance written resource_key:instance_key, each
// key in the form the API allows.
var instanceForm = regexp.MustCompile(`^[A-Za-z0-9\-_]+:[A-Za-z0-9\-_]+$`)

// instanceReference validates an argument that names a resource instance as
// resource_key:instance_key. It rejects any other form, and a resource key that
// has the form of a Permit ID, since the API returns the resource's key. The
// instance key can have that form: instance keys can be UUIDs. Unknown and null
// values pass.
type instanceReference struct{}

func (instanceReference) Description(context.Context) string {
	return "value must be a resource instance written resource_key:instance_key"
}

func (v instanceReference) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (instanceReference) ValidateString(
	_ context.Context, request validator.StringRequest, response *validator.StringResponse,
) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}
	value := request.ConfigValue.ValueString()
	if !instanceForm.MatchString(value) {
		response.Diagnostics.AddAttributeError(request.Path, "Invalid resource instance",
			fmt.Sprintf("%s is %q. Write the instance as resource_key:instance_key, such as "+
				"\"folder:reports\": the keys hold letters, digits, \"-\" and \"_\".",
				request.Path, value))
		return
	}
	resourceKey, _, _ := strings.Cut(value, ":")
	if common.HasIDForm(resourceKey) {
		response.Diagnostics.AddAttributeError(request.Path, "Expected a key, got an ID",
			fmt.Sprintf("%s is %q, whose resource %q has the form of a Permit ID: a UUID, "+
				"with or without its dashes. Name the resource by its key, such as "+
				"permitio_resource.<name>.key, not its id. A key that has this form is not "+
				"accepted here either.", request.Path, value, resourceKey))
	}
}
