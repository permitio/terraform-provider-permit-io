package common

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// JSONObject returns a validator for a JSON attribute that the API takes only as
// an object. It rejects valid JSON other than an object, such as an array or null,
// so that the plan fails instead of the apply. Its error has summary, and the
// detail detailFormat with its one %s replaced by what the value is: "an array",
// "a string", "a number", "a boolean" or "null". JSON that is not valid is left to
// the attribute's JSON type, which rejects it. Unknown and null values pass.
func JSONObject(summary, detailFormat string) validator.String {
	return jsonObjectValidator{summary: summary, detailFormat: detailFormat}
}

type jsonObjectValidator struct {
	summary      string
	detailFormat string
}

func (jsonObjectValidator) Description(context.Context) string {
	return "value must be a JSON object"
}

func (v jsonObjectValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v jsonObjectValidator) ValidateString(
	_ context.Context, request validator.StringRequest, response *validator.StringResponse,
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
	response.Diagnostics.AddAttributeError(request.Path, v.summary,
		fmt.Sprintf(v.detailFormat, kind))
}
