package roles

import (
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type roleModel struct {
	Id             types.String         `tfsdk:"id"`
	OrganizationId types.String         `tfsdk:"organization_id"`
	ProjectId      types.String         `tfsdk:"project_id"`
	EnvironmentId  types.String         `tfsdk:"environment_id"`
	CreatedAt      types.String         `tfsdk:"created_at"`
	UpdatedAt      types.String         `tfsdk:"updated_at"`
	Key            types.String         `tfsdk:"key"`
	Name           types.String         `tfsdk:"name"`
	Description    types.String         `tfsdk:"description"`
	Permissions    types.Set            `tfsdk:"permissions"`
	Extends        types.Set            `tfsdk:"extends"`
	Attributes     jsontypes.Normalized `tfsdk:"attributes"`

	ResourceId types.String `tfsdk:"resource_id"`
	Resource   types.String `tfsdk:"resource"`
}

func (m *roleModel) isResourceRole() bool {
	return !m.Resource.IsNull()
}

// RoleRead is a top-level role or a role of a resource as the API returns it. The
// provider reads roles itself, not with the SDK's models: the SDK's RoleRead takes
// only strings as attribute values, and its ResourceRoleRead has no attributes. It
// is exported for apicoverage, which decodes the spec's answers into it.
type RoleRead struct {
	ID             string    `json:"id"`
	Key            string    `json:"key"`
	Name           string    `json:"name"`
	Description    *string   `json:"description"`
	Permissions    []string  `json:"permissions"`
	Extends        []string  `json:"extends"`
	OrganizationID string    `json:"organization_id"`
	ProjectID      string    `json:"project_id"`
	EnvironmentID  string    `json:"environment_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	// ResourceID is the ID of the role's resource, and empty for a top-level role.
	ResourceID string `json:"resource_id"`
	// Attributes is nil when the answer has no attributes or null.
	Attributes map[string]any `json:"attributes"`
}

// tfModelFromRoleRead returns the model of the role the API answered with.
// resourceKey is the key of the role's resource, or nil for a top-level role.
// priorAttributes are the attributes of the plan, the prior state or the data
// source's configuration, which the model keeps when the API holds the same
// attributes (see common.OptionalJSONObjectValue).
func tfModelFromRoleRead(m RoleRead, resourceKey *string,
	priorAttributes jsontypes.Normalized,
) (roleModel, error) {
	attributes, err := common.OptionalJSONObjectValue(m.Attributes, priorAttributes)
	if err != nil {
		return roleModel{}, fmt.Errorf("encoding the attributes of role %q: %w", m.Key, err)
	}
	r := roleModel{
		Id:             types.StringValue(m.ID),
		Key:            types.StringValue(m.Key),
		Name:           types.StringValue(m.Name),
		Description:    types.StringPointerValue(m.Description),
		EnvironmentId:  types.StringValue(m.EnvironmentID),
		ProjectId:      types.StringValue(m.ProjectID),
		OrganizationId: types.StringValue(m.OrganizationID),
		CreatedAt:      types.StringValue(m.CreatedAt.String()),
		UpdatedAt:      types.StringValue(m.UpdatedAt.String()),
		Permissions:    stringSet(m.Permissions),
		Extends:        stringSet(m.Extends),
		Attributes:     attributes,
		ResourceId:     types.StringNull(),
		Resource:       types.StringNull(),
	}
	if resourceKey != nil {
		r.Resource = types.StringValue(*resourceKey)
		r.ResourceId = types.StringValue(m.ResourceID)
	}
	return r, nil
}

// stringSet returns values as a set of strings, empty when there are none.
func stringSet(values []string) types.Set {
	elements := make([]attr.Value, 0, len(values))
	for _, value := range values {
		elements = append(elements, types.StringValue(value))
	}
	return types.SetValueMust(types.StringType, elements)
}
