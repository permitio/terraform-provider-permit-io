package common

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// AttributeTypes are the types of attribute that Permit has. The SDK's AttributeType
// enum lacks object and object_array, so the provider keeps its own list.
var AttributeTypes = []string{
	"bool", "number", "string", "time", "array", "json", "object", "object_array",
}

// AttributeTypeDescription is the markdown description of an attribute's type
// argument, made from AttributeTypes so that the documentation lists the types the
// validator accepts.
var AttributeTypeDescription = attributeTypeDescription()

// attributeTypeDescription returns "The type of the attribute: " and AttributeTypes,
// each in backticks, the last after "or".
func attributeTypeDescription() string {
	quoted := make([]string, len(AttributeTypes))
	for i, attributeType := range AttributeTypes {
		quoted[i] = "`" + attributeType + "`"
	}
	last := len(quoted) - 1
	return "The type of the attribute: " + strings.Join(quoted[:last], ", ") + " or " +
		quoted[last] + "."
}

// AttributeTypeValidator rejects an attribute type that Permit does not have. It
// validates the type argument of permitio_user_attribute and of
// permitio_tenant_attribute, and the type of a resource attribute, an element of
// the attributes map of permitio_resource. The error names the attribute: a
// resource attribute by its key in the map, a user or tenant attribute by the key
// argument beside the type. Subject names that non-map attribute in the error,
// "user attribute" or "tenant attribute", and defaults to "user attribute" so the
// zero value validates a user attribute.
type AttributeTypeValidator struct {
	Subject string
}

func (v AttributeTypeValidator) Description(context.Context) string {
	return fmt.Sprintf("value must be one of: %q", AttributeTypes)
}

func (v AttributeTypeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

// ValidateString skips a null type, which the framework reports when the type is
// required, and an unknown one, which Terraform's validate walk holds for a value
// from a variable or another resource.
//
// The error about a resource attribute points at its element in the attributes map,
// not at the element's type: Terraform 1.5 and OpenTofu 1.13 show an error at an
// attribute nested in a map element on the first line of the resource block, but
// show one at the element on the line of its key.
func (v AttributeTypeValidator) ValidateString(
	ctx context.Context, request validator.StringRequest, response *validator.StringResponse,
) {
	if request.ConfigValue.IsNull() || request.ConfigValue.IsUnknown() {
		return
	}
	value := request.ConfigValue.ValueString()
	if slices.Contains(AttributeTypes, value) {
		return
	}
	allowed := fmt.Sprintf("the type must be one of: %q.", AttributeTypes)
	element := request.Path.ParentPath()
	if step, _ := element.Steps().LastStep(); step != nil {
		if key, ok := step.(path.PathStepElementKeyString); ok {
			response.Diagnostics.AddAttributeError(element, "Invalid resource attribute type",
				fmt.Sprintf("Resource attribute %q has type %q; %s", string(key), value, allowed))
			return
		}
	}
	noun := v.Subject
	if noun == "" {
		noun = "user attribute"
	}
	response.Diagnostics.AddAttributeError(request.Path, fmt.Sprintf("Invalid %s type", noun),
		fmt.Sprintf("%s has type %q; %s", attributeSubject(ctx, request, noun), value, allowed))
}

// attributeSubject returns the subject of a sentence about the attribute whose type
// request validates: the attribute named by the key argument beside the type, or
// "The <noun>" while that key is not known. noun is the lowercase object name, such
// as "user attribute".
func attributeSubject(ctx context.Context, request validator.StringRequest, noun string) string {
	var key types.String
	diags := request.Config.GetAttribute(ctx, request.Path.ParentPath().AtName("key"), &key)
	if diags.HasError() || key.IsNull() || key.IsUnknown() {
		return "The " + noun
	}
	return fmt.Sprintf("%s %q", upperFirst(noun), key.ValueString())
}

// upperFirst returns noun with its first letter in upper case, so that
// "user attribute" becomes "User attribute".
func upperFirst(noun string) string {
	if noun == "" {
		return noun
	}
	return strings.ToUpper(noun[:1]) + noun[1:]
}
