package role_derivations

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// conditionsModel is the state of permitio_role_derivation_conditions.
type conditionsModel struct {
	Resource              types.String `tfsdk:"resource"`
	Role                  types.String `tfsdk:"role"`
	NoDirectRolesOnObject types.Bool   `tfsdk:"no_direct_roles_on_object"`
}

// DerivationSettings is the conditions of the derivations that grant a role, as
// the API sends and returns them. It is exported for apicoverage, which decodes the
// spec's answer to the PUT of the conditions into it.
type DerivationSettings struct {
	NoDirectRolesOnObject bool `json:"no_direct_roles_on_object"`
}

// DerivedRoleRead is the part of a resource role that holds its derivations:
// GrantedTo is nil until a derivation first grants the role. It is exported for
// apicoverage, which decodes the spec's answer to the read of the role into it.
type DerivedRoleRead struct {
	GrantedTo *struct {
		When *DerivationSettings `json:"when"`
	} `json:"granted_to"`
}

// settings returns the conditions of the role's derivations, or nil when no
// derivation has granted the role. A role whose derivations have no conditions
// object has the API's defaults.
func (r DerivedRoleRead) settings() *DerivationSettings {
	if r.GrantedTo == nil {
		return nil
	}
	if r.GrantedTo.When == nil {
		return &DerivationSettings{}
	}
	return r.GrantedTo.When
}

// conditionsID names the conditions in diagnostics the way their import ID does,
// as resource:role.
func conditionsID(model conditionsModel) string {
	return model.Resource.ValueString() + ":" + model.Role.ValueString()
}
