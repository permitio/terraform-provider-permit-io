package role_derivations

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/models"
)

type roleDerivationModel struct {
	Resource         types.String         `tfsdk:"resource"`
	Role             types.String         `tfsdk:"role"`
	OnResource       types.String         `tfsdk:"on_resource"`
	ToRole           types.String         `tfsdk:"to_role"`
	LinkedByRelation types.String         `tfsdk:"linked_by"`
	When             *derivationWhenModel `tfsdk:"when"`
}

// derivationWhenModel is the optional when block of a role derivation: the
// conditions under which this derivation applies.
type derivationWhenModel struct {
	NoDirectRolesOnObject types.Bool `tfsdk:"no_direct_roles_on_object"`
}

func tfModelFromDerivedRoleRuleRead(plan roleDerivationModel, m models.DerivedRoleRuleRead) roleDerivationModel {
	r := roleDerivationModel{}

	r.Resource = plan.Resource
	r.ToRole = plan.ToRole
	r.OnResource = types.StringValue(m.OnResource)
	r.Role = types.StringValue(m.Role)
	r.LinkedByRelation = types.StringValue(m.LinkedByRelation)
	r.When = whenModelFromSDK(plan.When, m.When)

	return r
}

// whenModelFromSDK returns the when block for the state. It keeps the block null
// when the plan left it null and the API returns the default (false), so an unset
// block does not read back as a set one and cause a perpetual diff; it returns the
// API's value otherwise, so a value set outside Terraform shows as drift. read is
// nil-safe: the SDK getter returns false for a nil receiver.
func whenModelFromSDK(
	plan *derivationWhenModel,
	read *models.PermitBackendSchemasSchemaDerivedRoleRuleDerivationSettings,
) *derivationWhenModel {
	noDirectRoles := read.GetNoDirectRolesOnObject()
	if plan == nil && !noDirectRoles {
		return nil
	}
	return &derivationWhenModel{
		NoDirectRolesOnObject: types.BoolValue(noDirectRoles),
	}
}
