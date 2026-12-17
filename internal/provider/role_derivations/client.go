package role_derivations

import (
	"context"
	"fmt"

	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/samber/lo"
)

type apiClient struct {
	client *permit.Client
}

func (c *apiClient) Create(ctx context.Context, plan roleDerivationModel) (roleDerivationModel, error) {
	derivedRuleCreate := models.DerivedRoleRuleCreate{
		Role:             plan.Role.ValueString(),
		OnResource:       plan.OnResource.ValueString(),
		LinkedByRelation: plan.LinkedByRelation.ValueString(),
	}

	// Leave When nil when the block is unset, so the API applies its default.
	if plan.When != nil {
		derivedRuleCreate.When = &models.DerivationSettings{
			NoDirectRolesOnObject: plan.When.NoDirectRolesOnObject.ValueBool(),
		}
	}

	createdGrant, err := c.client.ImplicitGrants.Create(
		ctx,
		plan.Resource.ValueString(),
		plan.ToRole.ValueString(),
		derivedRuleCreate,
	)

	if err != nil {
		return roleDerivationModel{}, err
	}

	createdModel := tfModelFromDerivedRoleRuleRead(plan, *createdGrant)
	return createdModel, nil
}

func (c *apiClient) Read(ctx context.Context, plan roleDerivationModel) (roleDerivationModel, error) {
	targetRoleRead, err := c.client.ResourceRoles.Get(
		ctx, plan.Resource.ValueString(), plan.ToRole.ValueString())

	if err != nil {
		return roleDerivationModel{},
			fmt.Errorf("failed getting target role %s/%s: %w", plan.Resource.ValueString(), plan.ToRole.ValueString(), err)
	}

	var grants []models.DerivedRoleRuleRead
	if targetRoleRead.GrantedTo != nil {
		grants = targetRoleRead.GrantedTo.UsersWithRole
	}

	derivation, found := lo.Find(grants, func(item models.DerivedRoleRuleRead) bool {
		return item.OnResource == plan.OnResource.ValueString() &&
			item.Role == plan.Role.ValueString() &&
			item.LinkedByRelation == plan.LinkedByRelation.ValueString()
	})

	if !found {
		return roleDerivationModel{}, fmt.Errorf("derivation %w", common.ErrNotFound)
	}

	return tfModelFromDerivedRoleRuleRead(plan, derivation), nil
}

func (c *apiClient) Delete(ctx context.Context, plan roleDerivationModel) error {
	derivedRuleDelete := models.DerivedRoleRuleDelete{
		Role:             plan.Role.ValueString(),
		OnResource:       plan.OnResource.ValueString(),
		LinkedByRelation: plan.LinkedByRelation.ValueString(),
	}

	return c.client.ImplicitGrants.Delete(
		ctx,
		plan.Resource.ValueString(),
		plan.ToRole.ValueString(),
		derivedRuleDelete)
}
