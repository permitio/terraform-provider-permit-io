package conditionsetrules

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// generatedSetPrefix starts the key of the user set the API generates for each
// top-level role and of the resource set it generates for each resource; the rest
// of the key is the role's or the resource's key.
const generatedSetPrefix = "__autogen_"

type ConditionSetRuleModel struct {
	Id             types.String `tfsdk:"id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	UserSet        types.String `tfsdk:"user_set"`
	Permission     types.String `tfsdk:"permission"`
	ResourceSet    types.String `tfsdk:"resource_set"`
	IsRole         types.Bool   `tfsdk:"is_role"`
	IsResource     types.Bool   `tfsdk:"is_resource"`
}

type ConditionSetRuleClient struct {
	client *permit.Client
	// api sends the create and delete requests: the SDK sends is_role and
	// is_resource as false always.
	api *apiclient.Client
}

// ruleRequest is the body that assigns or unassigns a condition set rule.
type ruleRequest struct {
	UserSet     string `json:"user_set"`
	Permission  string `json:"permission"`
	ResourceSet string `json:"resource_set"`
	IsRole      bool   `json:"is_role"`
	IsResource  bool   `json:"is_resource"`
}

// newRuleRequest returns the body that assigns or unassigns the rule of model.
func newRuleRequest(model ConditionSetRuleModel) ruleRequest {
	return ruleRequest{
		UserSet:     model.UserSet.ValueString(),
		Permission:  model.Permission.ValueString(),
		ResourceSet: model.ResourceSet.ValueString(),
		IsRole:      model.IsRole.ValueBool(),
		IsResource:  model.IsResource.ValueBool(),
	}
}

// Read finds the rule of data and returns data with its IDs. A flag that data
// does not have, as in a state that 1.0 wrote, reads as false.
func (c *ConditionSetRuleClient) Read(ctx context.Context, data ConditionSetRuleModel) (ConditionSetRuleModel, error) {
	data.IsRole = types.BoolValue(data.IsRole.ValueBool())
	data.IsResource = types.BoolValue(data.IsResource.ValueBool())
	userSet := data.UserSet.ValueString()
	if data.IsRole.ValueBool() {
		userSet = generatedSetKey(userSet)
	}
	resourceSet := data.ResourceSet.ValueString()
	if data.IsResource.ValueBool() {
		resourceSet = generatedSetKey(resourceSet)
	}
	rules, err := c.client.Api.ConditionSets.ListSetPermissions(
		ctx, userSet, permissionFilterValue(data.Permission.ValueString()), resourceSet,
	)

	if err != nil {
		return ConditionSetRuleModel{}, err
	}

	// The list is filtered server-side by user_set/permission/resource_set, so an
	// empty result means the rule was removed outside of Terraform.
	if len(rules) == 0 {
		return ConditionSetRuleModel{}, fmt.Errorf("condition set rule %w", common.ErrNotFound)
	}

	rule := rules[0]
	data.Id = types.StringValue(rule.Id)
	data.OrganizationId = types.StringValue(rule.OrganizationId)
	data.ProjectId = types.StringValue(rule.ProjectId)
	data.EnvironmentId = types.StringValue(rule.EnvironmentId)

	return data, nil
}

func (c *ConditionSetRuleClient) Create(ctx context.Context, rulePlan *ConditionSetRuleModel) error {
	var ruleRead []models.ConditionSetRuleRead
	err := c.api.Do(ctx, http.MethodPost, c.api.FactsURL("set_rules"),
		newRuleRequest(*rulePlan), &ruleRead)
	if err != nil {
		return err
	}
	if len(ruleRead) == 0 {
		return errors.New("the API answered the create with no condition set rule")
	}

	rulePlan.Id = types.StringValue(ruleRead[0].Id)
	rulePlan.OrganizationId = types.StringValue(ruleRead[0].OrganizationId)
	rulePlan.ProjectId = types.StringValue(ruleRead[0].ProjectId)
	rulePlan.EnvironmentId = types.StringValue(ruleRead[0].EnvironmentId)

	return nil
}

func (c *ConditionSetRuleClient) Delete(ctx context.Context, rulePlan *ConditionSetRuleModel) error {
	return c.api.Do(ctx, http.MethodDelete, c.api.FactsURL("set_rules"),
		newRuleRequest(*rulePlan), nil)
}

// generatedSetKey returns the key of the set the API generates for the role or the
// resource with key key, which the API lists a rule with is_role or is_resource by.
// Like the API, it does not add the prefix to a key that has it already.
func generatedSetKey(key string) string {
	if strings.HasPrefix(key, generatedSetPrefix) {
		return key
	}
	return generatedSetPrefix + key
}

// permissionFilterValue normalizes a permission for the ListSetPermissions
// filter, which matches on the action key or the resource-action id but not the
// "{resource_key}:{action_key}" form. Strip the resource prefix so live rules
// aren't read as deleted; ids and bare action keys pass through unchanged.
func permissionFilterValue(permission string) string {
	if _, action, found := strings.Cut(permission, ":"); found {
		return action
	}
	return permission
}
