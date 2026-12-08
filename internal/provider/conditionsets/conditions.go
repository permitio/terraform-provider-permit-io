package conditionsets

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// conditionsObject is the validator of conditions. It rejects JSON that is not an
// object, such as a list of conditions without the allOf around them, which the
// API cannot take. JSON that is not valid is left to the attribute's type, which
// rejects it. Unknown and null values pass.
type conditionsObject struct{}

func (conditionsObject) Description(context.Context) string {
	return "value must be a JSON object"
}

func (v conditionsObject) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (conditionsObject) ValidateString(_ context.Context, request validator.StringRequest,
	response *validator.StringResponse,
) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}
	var value any
	if err := json.Unmarshal([]byte(request.ConfigValue.ValueString()), &value); err != nil {
		return
	}
	var kind string
	switch value.(type) {
	case map[string]any:
		return
	case []any:
		kind = "a JSON list"
	case string:
		kind = "a JSON string"
	case bool:
		kind = "a JSON boolean"
	case nil:
		kind = "JSON null"
	default:
		kind = "a JSON number"
	}
	response.Diagnostics.AddAttributeError(request.Path, "Conditions must be a JSON object",
		fmt.Sprintf("%s is %s, not a JSON object. Write the conditions as an object, such "+
			"as jsonencode({ allOf = [ ... ] }), and put a list of conditions inside allOf "+
			"or anyOf.", request.Path, kind))
}
