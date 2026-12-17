package users

import (
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// userModel is the state of the permitio_user data source.
type userModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	Key            types.String `tfsdk:"key"`
	Email          types.String `tfsdk:"email"`
	FirstName      types.String `tfsdk:"first_name"`
	LastName       types.String `tfsdk:"last_name"`
	Attributes     types.String `tfsdk:"attributes"`
}

func tfModelFromUserRead(m models.UserRead) (userModel, error) {
	r := userModel{}
	r.Id = types.StringValue(m.ID)
	r.Key = types.StringValue(m.Key)
	r.Email = stringOrNull(m.Email)
	r.FirstName = stringOrNull(m.FirstName)
	r.LastName = stringOrNull(m.LastName)
	r.EnvironmentId = types.StringValue(m.EnvironmentID)
	r.ProjectId = types.StringValue(m.ProjectID)
	r.OrganizationId = types.StringValue(m.OrganizationID)

	if len(m.Attributes) > 0 {
		attributesJSON, err := json.Marshal(m.Attributes)
		if err != nil {
			return userModel{}, fmt.Errorf("encoding the attributes: %w", err)
		}
		r.Attributes = types.StringValue(string(attributesJSON))
	} else {
		r.Attributes = types.StringNull()
	}

	return r, nil
}

// stringOrNull returns s as a types.String, null when s is "". The SDK reads a
// user's missing email or name as "", where v1 held a nil pointer that mapped to
// null, so the data source keeps a user without one null.
func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// userResourceModel is the state of a permitio_user.
type userResourceModel struct {
	Id             types.String         `tfsdk:"id"`
	OrganizationId types.String         `tfsdk:"organization_id"`
	ProjectId      types.String         `tfsdk:"project_id"`
	EnvironmentId  types.String         `tfsdk:"environment_id"`
	Key            types.String         `tfsdk:"key"`
	Email          types.String         `tfsdk:"email"`
	FirstName      types.String         `tfsdk:"first_name"`
	LastName       types.String         `tfsdk:"last_name"`
	Attributes     jsontypes.Normalized `tfsdk:"attributes"`
}

// userRead is a user as the API returns it, without the roles and tenants, which
// the resource does not manage.
type userRead struct {
	ID             string         `json:"id"`
	Key            string         `json:"key"`
	Email          *string        `json:"email"`
	FirstName      *string        `json:"first_name"`
	LastName       *string        `json:"last_name"`
	Attributes     map[string]any `json:"attributes"`
	OrganizationID string         `json:"organization_id"`
	ProjectID      string         `json:"project_id"`
	EnvironmentID  string         `json:"environment_id"`
}

// userCreate is the body of the request that creates a user. The fields left out
// of the configuration are left out of it. It never has role_assignments: roles
// are assigned with the role assignment resources.
type userCreate struct {
	Key        string         `json:"key"`
	Email      *string        `json:"email,omitempty"`
	FirstName  *string        `json:"first_name,omitempty"`
	LastName   *string        `json:"last_name,omitempty"`
	Attributes map[string]any `json:"attributes,omitempty"`
}

// userUpdate is the body of the request that updates a user. The API overwrites
// each field the body has, so it has them all: an email or name left out of the
// configuration is sent as null, which clears it. The API replaces the attributes
// whole, so attributes left out of the configuration are sent as {}, which clears
// them, as permitio_tenant clears a tenant's.
type userUpdate struct {
	Email      *string        `json:"email"`
	FirstName  *string        `json:"first_name"`
	LastName   *string        `json:"last_name"`
	Attributes map[string]any `json:"attributes"`
}

// toModel returns the model of the user the API answered with. priorAttributes is
// the attributes of the plan or the prior state, which the model keeps when the
// API holds the same attributes; see common.OptionalJSONObjectValue.
func (u userRead) toModel(priorAttributes jsontypes.Normalized) (userResourceModel, error) {
	attributes, err := common.OptionalJSONObjectValue(u.Attributes, priorAttributes)
	if err != nil {
		return userResourceModel{}, fmt.Errorf("encoding the attributes: %w", err)
	}
	return userResourceModel{
		Id:             types.StringValue(u.ID),
		OrganizationId: types.StringValue(u.OrganizationID),
		ProjectId:      types.StringValue(u.ProjectID),
		EnvironmentId:  types.StringValue(u.EnvironmentID),
		Key:            types.StringValue(u.Key),
		Email:          types.StringPointerValue(u.Email),
		FirstName:      types.StringPointerValue(u.FirstName),
		LastName:       types.StringPointerValue(u.LastName),
		Attributes:     attributes,
	}, nil
}
