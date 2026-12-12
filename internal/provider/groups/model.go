package groups

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// defaultResourceType is the resource type of a group whose configuration names
// none, as the API's default.
const defaultResourceType = "group"

// groupModel is the state of a permitio_group.
type groupModel struct {
	Id           types.String `tfsdk:"id"`
	Key          types.String `tfsdk:"key"`
	Tenant       types.String `tfsdk:"tenant"`
	ResourceType types.String `tfsdk:"resource_type"`
}

// groupCreate is the body of the request that creates a group.
type groupCreate struct {
	Key          string `json:"group_instance_key"`
	Tenant       string `json:"group_tenant"`
	ResourceType string `json:"group_resource_type_key"`
}

// groupRead is a group as the direct read returns it, with its resource type in
// ResourceType.
type groupRead struct {
	ID           string  `json:"id"`
	Key          string  `json:"group_instance_key"`
	Tenant       string  `json:"group_tenant"`
	ResourceType *string `json:"group_resource_type_key"`
}

// resourceType returns the group's resource type, or the API's default when the
// answer has none.
func (g groupRead) resourceType() string {
	if g.ResourceType == nil || *g.ResourceType == "" {
		return defaultResourceType
	}
	return *g.ResourceType
}
