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

// memberModel is the state of a permitio_group_member.
type memberModel struct {
	Id    types.String `tfsdk:"id"`
	Group types.String `tfsdk:"group"`
	User  types.String `tfsdk:"user"`
}

// memberBody is the body of the requests that add a user to a group and remove
// it, a GroupAssignUser.
type memberBody struct {
	Tenant string `json:"tenant"`
}

// listedMember is a user of a group, as the group's user list gives it.
type listedMember struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// nestingModel is the state of a permitio_group_nesting.
type nestingModel struct {
	Id          types.String `tfsdk:"id"`
	ParentGroup types.String `tfsdk:"parent_group"`
	ChildGroup  types.String `tfsdk:"child_group"`
}

// childBody is the body of the requests that make a group the child of another and
// undo it, a GroupAssignment.
type childBody struct {
	Key string `json:"group_instance_key"`
}
