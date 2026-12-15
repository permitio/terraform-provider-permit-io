package common

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// ImportState sets the attributes of an imported object from its import ID. The
// format names those attributes in the order the ID gives them, separated by ":",
// such as "object_resource:key". With one attribute, the whole ID is its value,
// so a key that contains ":" can be imported. With more, the ID must have one
// non-empty part for each attribute: an object with a key that contains ":"
// cannot be imported, and its ID fails with an error that gives the format.
func ImportState(ctx context.Context, format string, request resource.ImportStateRequest,
	response *resource.ImportStateResponse,
) {
	parts, ok := ImportIDParts(format, request.ID, &response.Diagnostics)
	if !ok {
		return
	}
	for i, attribute := range strings.Split(format, ":") {
		response.Diagnostics.Append(
			response.State.SetAttribute(ctx, path.Root(attribute), parts[i])...)
	}
}

// ImportIDParts splits an import ID in format, whose parts are separated by ":",
// as ImportState does, for a resource that sets its attributes from the parts
// itself. On a malformed ID it adds ImportState's error to diags and returns false.
func ImportIDParts(format, id string, diags *diag.Diagnostics) ([]string, bool) {
	names := strings.Split(format, ":")
	parts := []string{id}
	if len(names) > 1 {
		parts = strings.Split(id, ":")
	}
	if len(parts) != len(names) || slices.Contains(parts, "") {
		detail := fmt.Sprintf("Expected an import ID in the format %q, got %q.", format, id)
		if len(names) > 1 {
			detail += " Each part must be non-empty and cannot contain \":\", so an " +
				"object whose key contains \":\" cannot be imported."
		}
		diags.AddError("Invalid import ID", detail)
		return nil, false
	}
	return parts, true
}
