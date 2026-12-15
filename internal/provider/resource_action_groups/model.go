package resource_action_groups

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// actionGroupModel is the state of a permitio_resource_action_group.
type actionGroupModel struct {
	Id             types.String         `tfsdk:"id"`
	OrganizationId types.String         `tfsdk:"organization_id"`
	ProjectId      types.String         `tfsdk:"project_id"`
	EnvironmentId  types.String         `tfsdk:"environment_id"`
	ResourceId     types.String         `tfsdk:"resource_id"`
	Resource       types.String         `tfsdk:"resource"`
	Key            types.String         `tfsdk:"key"`
	Name           types.String         `tfsdk:"name"`
	Description    types.String         `tfsdk:"description"`
	Actions        types.Set            `tfsdk:"actions"`
	Attributes     jsontypes.Normalized `tfsdk:"attributes"`
}

// ActionGroupRead is an action group as the API returns it. The API returns the
// actions as keys in key order. It is exported for apicoverage, which decodes the
// spec's answers into it.
type ActionGroupRead struct {
	ID             string         `json:"id"`
	Key            string         `json:"key"`
	Name           string         `json:"name"`
	Description    *string        `json:"description"`
	Actions        []string       `json:"actions"`
	Attributes     map[string]any `json:"attributes"`
	OrganizationID string         `json:"organization_id"`
	ProjectID      string         `json:"project_id"`
	EnvironmentID  string         `json:"environment_id"`
	ResourceID     string         `json:"resource_id"`
}

// actionGroupCreate is the body of the request that creates an action group. A
// description or attributes left out of the configuration are left out of it.
type actionGroupCreate struct {
	Key         string         `json:"key"`
	Name        string         `json:"name"`
	Description *string        `json:"description,omitempty"`
	Actions     []string       `json:"actions"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

// actionGroupUpdate is the body of the request that updates an action group. The
// API overwrites each field the body has, so it has them all: a description or
// attributes left out of the configuration are sent as null, which clears them,
// and the actions replace the group's actions.
type actionGroupUpdate struct {
	Name        string         `json:"name"`
	Description *string        `json:"description"`
	Actions     []string       `json:"actions"`
	Attributes  map[string]any `json:"attributes"`
}

// requestFields returns the actions and attributes of plan as the API takes them.
// The attributes are nil when plan has none.
func requestFields(ctx context.Context, plan actionGroupModel) ([]string, map[string]any, error) {
	actions := []string{}
	if diags := plan.Actions.ElementsAs(ctx, &actions, false); diags.HasError() {
		return nil, nil, fmt.Errorf("reading the actions: %v", diags)
	}
	attributes, err := common.OptionalJSONObject(plan.Attributes)
	if err != nil {
		return nil, nil, fmt.Errorf("attributes: %w", err)
	}
	return actions, attributes, nil
}

// toModel returns the model of the action group the API answered with, in the
// resource with key resourceKey. priorAttributes is the attributes of the plan or
// the prior state, which the model keeps when the API holds the same attributes;
// see common.OptionalJSONObjectValue.
func (g ActionGroupRead) toModel(ctx context.Context, resourceKey string,
	priorAttributes jsontypes.Normalized,
) (actionGroupModel, error) {
	actions, diags := types.SetValueFrom(ctx, types.StringType, g.Actions)
	if diags.HasError() {
		return actionGroupModel{}, fmt.Errorf("reading the actions: %v", diags)
	}
	attributes, err := common.OptionalJSONObjectValue(g.Attributes, priorAttributes)
	if err != nil {
		return actionGroupModel{}, fmt.Errorf("encoding the attributes: %w", err)
	}
	return actionGroupModel{
		Id:             types.StringValue(g.ID),
		OrganizationId: types.StringValue(g.OrganizationID),
		ProjectId:      types.StringValue(g.ProjectID),
		EnvironmentId:  types.StringValue(g.EnvironmentID),
		ResourceId:     types.StringValue(g.ResourceID),
		Resource:       types.StringValue(resourceKey),
		Key:            types.StringValue(g.Key),
		Name:           types.StringValue(g.Name),
		Description:    types.StringPointerValue(g.Description),
		Actions:        actions,
		Attributes:     attributes,
	}, nil
}
