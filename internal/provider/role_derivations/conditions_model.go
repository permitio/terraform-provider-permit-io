package role_derivations

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

// conditionsModel is the state of permitio_role_derivation_conditions.
type conditionsModel struct {
	Resource              types.String `tfsdk:"resource"`
	Role                  types.String `tfsdk:"role"`
	NoDirectRolesOnObject types.Bool   `tfsdk:"no_direct_roles_on_object"`
}

// derivationSettings returns the conditions of the derivations of a role whose
// granted_to is grantedTo, or nil when no derivation has granted the role, which has
// no granted_to. A role whose derivations have no conditions object has the API's
// defaults.
func derivationSettings(grantedTo *models.DerivedRoleBlockRead) *models.DerivationSettings {
	if grantedTo == nil {
		return nil
	}
	if grantedTo.When == nil {
		return &models.DerivationSettings{}
	}
	return grantedTo.When
}

// conditionsID names the conditions in diagnostics the way their import ID does,
// as resource:role.
func conditionsID(model conditionsModel) string {
	return model.Resource.ValueString() + ":" + model.Role.ValueString()
}
