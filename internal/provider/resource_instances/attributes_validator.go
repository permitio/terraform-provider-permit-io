package resource_instances

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// attributesObjectValidator rejects attributes that hold valid JSON other than an
// object, such as a list or null, so that the plan fails instead of the apply. It
// leaves a null or unknown value alone, and JSON that is not valid to the
// attribute's JSON type, which reports it.
type attributesObjectValidator struct{}

var _ validator.String = attributesObjectValidator{}

func (v attributesObjectValidator) Description(ctx context.Context) string {
	return v.MarkdownDescription(ctx)
}

func (attributesObjectValidator) MarkdownDescription(context.Context) string {
	return "value must be a JSON object"
}

func (attributesObjectValidator) ValidateString(
	_ context.Context, request validator.StringRequest, response *validator.StringResponse,
) {
	// A null or unknown value's string is empty, which is not JSON either.
	var value any
	if json.Unmarshal([]byte(request.ConfigValue.ValueString()), &value) != nil {
		return
	}
	var kind string
	switch value.(type) {
	case map[string]any:
		return
	case []any:
		kind = "an array"
	case string:
		kind = "a string"
	case float64:
		kind = "a number"
	case bool:
		kind = "a boolean"
	default:
		kind = "null"
	}
	response.Diagnostics.AddAttributeError(request.Path, "Invalid resource instance attributes",
		fmt.Sprintf("attributes must be a JSON object, such as jsonencode({ pages = 12 }) "+
			"returns, not %s. Leave the argument out for an instance without attributes.", kind))
}
