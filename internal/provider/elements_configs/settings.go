package elements_configs

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// digitsForm matches, after the spaces around it are trimmed, a string that Permit
// stores as a whole number in a setting: digits in any script, with a sign and
// single underscores between them.
var digitsForm = regexp.MustCompile(`^[+-]?\p{Nd}+(?:_\p{Nd}+)*$`)

// requestSettings returns the settings of the plan as a request sends them: {} when
// the configuration has none, since the API requires the field.
func requestSettings(settings jsontypes.Normalized) (map[string]any, error) {
	if settings.IsNull() || settings.IsUnknown() {
		return map[string]any{}, nil
	}
	object, err := common.DecodeJSONObject(settings.ValueString())
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	return object, nil
}

// settingsValue returns the settings the API answered with as the value of the
// settings attribute, whose plan or prior state is prior. A setting the API holds
// as null is left out, as if it were not set. The API stores true and false as 1
// and 0, so when prior holds the same settings with booleans in place of those
// numbers, settingsValue returns prior; see common.OptionalJSONObjectValue for the
// rest.
func settingsValue(answered map[string]any, prior jsontypes.Normalized) (
	jsontypes.Normalized, error,
) {
	settings := map[string]any{}
	for name, value := range answered {
		if value != nil {
			settings[name] = value
		}
	}
	if storedAs(prior, settings) {
		return prior, nil
	}
	return common.OptionalJSONObjectValue(settings, prior)
}

// storedAs reports whether prior is a non-empty JSON object that the API stores as
// settings, which it decoded with each number as a float64.
func storedAs(prior jsontypes.Normalized, settings map[string]any) bool {
	if prior.IsNull() || prior.IsUnknown() {
		return false
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(prior.ValueString()), &decoded); err != nil ||
		len(decoded) == 0 || len(decoded) != len(settings) {
		return false
	}
	for name, value := range decoded {
		stored, ok := settings[name]
		if !ok {
			return false
		}
		if !reflect.DeepEqual(value, stored) && !reflect.DeepEqual(storedForm(value), stored) {
			return false
		}
	}
	return true
}

// storedForm returns a setting as the API stores it: a boolean as 1 or 0, and any
// other value as it is.
func storedForm(value any) any {
	flag, ok := value.(bool)
	switch {
	case !ok:
		return value
	case flag:
		return float64(1)
	default:
		return float64(0)
	}
}

// settingsValidator rejects a settings object with a value that Permit does not
// store as written: null, an object, a list, a number with a fraction, or a string
// of digits, which it stores as a number. Settings that are not a JSON object are
// left to the JSON type and to common.JSONObject. Unknown and null values pass.
type settingsValidator struct{}

func (settingsValidator) Description(context.Context) string {
	return "each setting must be a string, a whole number or a boolean"
}

func (v settingsValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (settingsValidator) ValidateString(_ context.Context, request validator.StringRequest,
	response *validator.StringResponse,
) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}
	object, err := common.DecodeJSONObject(request.ConfigValue.ValueString())
	if err != nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(object)) {
		problem := settingProblem(object[name])
		if problem == "" {
			continue
		}
		response.Diagnostics.AddAttributeError(request.Path, "Invalid Elements setting",
			fmt.Sprintf("The setting %q %s. Each setting is a string, a whole number or a "+
				"boolean.", name, problem))
	}
}

// settingProblem says why Permit does not store value, a setting decoded with each
// number as a json.Number, as written, or returns "" when it does.
func settingProblem(value any) string {
	switch value := value.(type) {
	case bool:
		return ""
	case string:
		if digitsForm.MatchString(strings.TrimSpace(value)) {
			return fmt.Sprintf("is %q, a string of digits, which Permit stores as a "+
				"number: write the number without quotes, or another string", value)
		}
		return ""
	case json.Number:
		number, ok := new(big.Float).SetString(string(value))
		if ok && !number.IsInt() {
			return "is " + string(value) + ", which Permit does not store: write a whole " +
				"number"
		}
		return ""
	case nil:
		return "is null: leave the setting out instead"
	case []any:
		return "is a list"
	default:
		return "is an object"
	}
}
