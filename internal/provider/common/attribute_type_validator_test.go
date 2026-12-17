package common

import (
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// permitAttributeTypes are the attribute types Permit has, written out so that a
// type dropped from AttributeTypes fails the tests.
var permitAttributeTypes = []string{
	"bool", "number", "string", "time", "array", "json", "object", "object_array",
}

// TestAttributeTypeValidatorDescription checks that the description lists every
// type Permit has, so the schema golden file records the rule.
func TestAttributeTypeValidatorDescription(t *testing.T) {
	v := AttributeTypeValidator{}
	description := v.Description(t.Context())
	for _, allowed := range permitAttributeTypes {
		if !strings.Contains(description, strconv.Quote(allowed)) {
			t.Errorf("description %q does not list %q", description, allowed)
		}
	}
	if markdown := v.MarkdownDescription(t.Context()); markdown != description {
		t.Errorf("markdown description is %q, want the description %q", markdown, description)
	}
}

// TestAttributeTypeDescription checks that the description of a type argument
// names every type Permit has, in the sentence the schemas used before it was made
// from AttributeTypes, so the schema snapshot stays the same.
func TestAttributeTypeDescription(t *testing.T) {
	for _, allowed := range permitAttributeTypes {
		if !strings.Contains(AttributeTypeDescription, "`"+allowed+"`") {
			t.Errorf("description %q does not list %q", AttributeTypeDescription, allowed)
		}
	}
	want := "The type of the attribute: `bool`, `number`, `string`, `time`, `array`, " +
		"`json`, `object` or `object_array`."
	if AttributeTypeDescription != want {
		t.Errorf("AttributeTypeDescription =\n%q, want\n%q", AttributeTypeDescription, want)
	}
}

// TestAttributeTypeValidatorAccepts checks that every type Permit has passes, and
// that a null or unknown type passes: the framework reports a required type that
// is null, and Terraform validates before a value from a variable is known.
func TestAttributeTypeValidatorAccepts(t *testing.T) {
	values := []types.String{types.StringNull(), types.StringUnknown()}
	for _, allowed := range permitAttributeTypes {
		values = append(values, types.StringValue(allowed))
	}
	for _, value := range values {
		for _, attributePath := range []path.Path{
			path.Root("type"),
			path.Root("attributes").AtMapKey("title").AtName("type"),
		} {
			var response validator.StringResponse
			AttributeTypeValidator{}.ValidateString(t.Context(), validator.StringRequest{
				Path:        attributePath,
				Config:      userAttributeConfig(t, tftypes.NewValue(tftypes.String, "department")),
				ConfigValue: value,
			}, &response)
			if response.Diagnostics.HasError() {
				t.Errorf("type %s at %s: got %v, want no error", value, attributePath,
					response.Diagnostics)
			}
		}
	}
}

// TestAttributeTypeValidatorRejects checks that an unknown type fails with an error
// that says which kind of attribute it is, names the attribute, lists the types
// Permit has, and points at a path every CLI shows on the attribute's line: the
// type of a user attribute, or the element of a resource attribute in the
// attributes map.
func TestAttributeTypeValidatorRejects(t *testing.T) {
	for _, tc := range []struct {
		name        string
		path        path.Path
		subject     string
		config      tfsdk.Config
		wantPath    path.Path
		wantSummary string
		wantDetail  string
	}{
		{
			name:        "resource attribute",
			path:        path.Root("attributes").AtMapKey("title").AtName("type"),
			wantPath:    path.Root("attributes").AtMapKey("title"),
			wantSummary: "Invalid resource attribute type",
			wantDetail:  `Resource attribute "title" has type "text"`,
		},
		{
			name:        "tenant attribute",
			path:        path.Root("type"),
			subject:     "tenant attribute",
			config:      userAttributeConfig(t, tftypes.NewValue(tftypes.String, "tier")),
			wantPath:    path.Root("type"),
			wantSummary: "Invalid tenant attribute type",
			wantDetail:  `Tenant attribute "tier" has type "text"`,
		},
		{
			name:        "user attribute with a known key",
			path:        path.Root("type"),
			config:      userAttributeConfig(t, tftypes.NewValue(tftypes.String, "department")),
			wantPath:    path.Root("type"),
			wantSummary: "Invalid user attribute type",
			wantDetail:  `User attribute "department" has type "text"`,
		},
		{
			name: "user attribute with an unknown key",
			path: path.Root("type"),
			config: userAttributeConfig(t,
				tftypes.NewValue(tftypes.String, tftypes.UnknownValue)),
			wantPath:    path.Root("type"),
			wantSummary: "Invalid user attribute type",
			wantDetail:  `The user attribute has type "text"`,
		},
		{
			name:        "user attribute in a schema without a key",
			path:        path.Root("type"),
			config:      configWithoutKey(t),
			wantPath:    path.Root("type"),
			wantSummary: "Invalid user attribute type",
			wantDetail:  `The user attribute has type "text"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var response validator.StringResponse
			AttributeTypeValidator{Subject: tc.subject}.ValidateString(t.Context(),
				validator.StringRequest{
					Path:        tc.path,
					Config:      tc.config,
					ConfigValue: types.StringValue("text"),
				}, &response)
			if len(response.Diagnostics) != 1 || !response.Diagnostics.HasError() {
				t.Fatalf("got %v, want one error", response.Diagnostics)
			}
			got := response.Diagnostics[0]
			withPath, ok := got.(diag.DiagnosticWithPath)
			if !ok || !withPath.Path().Equal(tc.wantPath) {
				t.Errorf("error has no path or another one (%v), want %s", got, tc.wantPath)
			}
			if got.Summary() != tc.wantSummary {
				t.Errorf("summary is %q, want %q", got.Summary(), tc.wantSummary)
			}
			if !strings.Contains(got.Detail(), tc.wantDetail) {
				t.Errorf("detail %q does not contain %q", got.Detail(), tc.wantDetail)
			}
			for _, allowed := range permitAttributeTypes {
				if !strings.Contains(got.Detail(), strconv.Quote(allowed)) {
					t.Errorf("detail %q does not list %q", got.Detail(), allowed)
				}
			}
		})
	}
}

// userAttributeConfig returns the configuration of a user attribute with the key
// and the type "text".
func userAttributeConfig(t *testing.T, key tftypes.Value) tfsdk.Config {
	t.Helper()
	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"key":  schema.StringAttribute{Required: true},
		"type": schema.StringAttribute{Required: true},
	}}
	return tfsdk.Config{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()),
		map[string]tftypes.Value{"key": key, "type": tftypes.NewValue(tftypes.String, "text")})}
}

// configWithoutKey returns a configuration whose schema has a type and no key.
func configWithoutKey(t *testing.T) tfsdk.Config {
	t.Helper()
	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"type": schema.StringAttribute{Required: true},
	}}
	return tfsdk.Config{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()),
		map[string]tftypes.Value{"type": tftypes.NewValue(tftypes.String, "text")})}
}
