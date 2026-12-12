package resources

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type ResourceClient struct {
	client *permit.Client
	// api sends the create, read and update requests, whose answers the provider
	// decodes into ResourceRead: the SDK cannot decode a resource with an attribute
	// of type object or object_array.
	api *apiclient.Client
}

func (d *ResourceClient) ResourceRead(ctx context.Context, data ResourceModel) (ResourceModel, error) {
	var resource ResourceRead
	err := d.api.Do(ctx, http.MethodGet, d.api.SchemaURL("resources", data.Key.ValueString()),
		nil, &resource)
	if err != nil {
		return ResourceModel{}, err
	}

	var actions map[string]actionsModel
	if resource.Actions != nil {
		actions = actionsFromAPI(resource.Actions)
	}

	state := ResourceModel{
		Id:             types.StringValue(resource.ID),
		OrganizationId: types.StringValue(resource.OrganizationID),
		ProjectId:      types.StringValue(resource.ProjectID),
		EnvironmentId:  types.StringValue(resource.EnvironmentID),
		CreatedAt:      types.StringValue(resource.CreatedAt.String()),
		UpdatedAt:      types.StringValue(resource.UpdatedAt.String()),
		Key:            types.StringValue(resource.Key),
		Name:           types.StringValue(resource.Name),
		Urn:            types.StringPointerValue(resource.Urn),
		Description:    types.StringPointerValue(resource.Description),
		Actions:        actions,
		Attributes:     newAttributesModelsWithPlan(resource.Attributes, data.Attributes),
	}
	return state, nil
}

func (r *ResourceClient) ResourceCreate(ctx context.Context, resourcePlan *ResourceModel) error {
	var (
		actions    map[string]models.ActionBlockEditable
		attributes map[string]models.AttributeBlockEditable
	)
	attributes = resourcePlan.Attributes.toSDK()
	actions = make(map[string]models.ActionBlockEditable)
	for actionKey, action := range resourcePlan.Actions {
		actions[actionKey] = models.ActionBlockEditable{
			Name:        action.Name.ValueStringPointer(),
			Description: action.Description.ValueStringPointer(),
		}
	}
	resourceCreate := models.ResourceCreate{
		Key:         resourcePlan.Key.ValueString(),
		Name:        resourcePlan.Name.ValueString(),
		Urn:         common.KnownStringPointer(resourcePlan.Urn),
		Description: common.KnownStringPointer(resourcePlan.Description),
		Actions:     actions,
		Attributes:  &attributes,
	}
	var resourceRead ResourceRead
	err := r.api.Do(ctx, http.MethodPost, r.api.SchemaURL("resources"), resourceCreate,
		&resourceRead)
	if err != nil {
		return err
	}
	if resourceRead.Actions == nil {
		return fmt.Errorf("the API answered the create of resource %q with no actions",
			resourcePlan.Key.ValueString())
	}
	resourcePlan.Actions = actionsFromAPI(resourceRead.Actions)
	resourcePlan.Attributes = newAttributesModelsWithPlan(resourceRead.Attributes, resourcePlan.Attributes)
	resourcePlan.Urn = types.StringPointerValue(resourceRead.Urn)
	resourcePlan.Description = types.StringPointerValue(resourceRead.Description)
	resourcePlan.CreatedAt = types.StringValue(resourceRead.CreatedAt.String())
	resourcePlan.UpdatedAt = types.StringValue(resourceRead.UpdatedAt.String())
	resourcePlan.Id = types.StringValue(resourceRead.ID)
	resourcePlan.OrganizationId = types.StringValue(resourceRead.OrganizationID)
	resourcePlan.ProjectId = types.StringValue(resourceRead.ProjectID)
	resourcePlan.EnvironmentId = types.StringValue(resourceRead.EnvironmentID)
	return nil
}

// ResourceUpdate sends the plan's resource. priorAttributes is the attributes of
// the prior state. The API keeps the attributes when the request nulls them and
// deletes them all for an empty object, so when the plan has no attributes and
// the prior state has some, it sends {} to delete them.
func (r *ResourceClient) ResourceUpdate(ctx context.Context, resourcePlan *ResourceModel,
	priorAttributes attributesModel,
) error {
	actions := make(map[string]models.ActionBlockEditable)
	for actionKey, action := range resourcePlan.Actions {
		// TODO: Known bug with Go SDK - null description doesn't get updated correctly
		actions[actionKey] = models.ActionBlockEditable{
			Name:        action.Name.ValueStringPointer(),
			Description: action.Description.ValueStringPointer(),
		}
	}
	attributes := resourcePlan.Attributes.toSDK()
	if resourcePlan.Attributes == nil && len(priorAttributes) > 0 {
		attributes = map[string]models.AttributeBlockEditable{}
	}
	resourceUpdate := models.ResourceUpdate{
		Name:        resourcePlan.Name.ValueStringPointer(),
		Urn:         common.KnownStringPointer(resourcePlan.Urn),
		Description: common.KnownStringPointer(resourcePlan.Description),
		Actions:     &actions,
		Attributes:  &attributes,
	}
	for actionKey, action := range *resourceUpdate.Actions {
		tflog.Info(ctx, fmt.Sprintf("Updating action: %s, %v", actionKey, action))
	}
	var resourceRead ResourceRead
	err := r.api.Do(ctx, http.MethodPatch, r.api.SchemaURL("resources",
		resourcePlan.Key.ValueString()), resourceUpdate, &resourceRead)
	if err != nil {
		return err
	}
	if resourceRead.Actions == nil {
		return fmt.Errorf("the API answered the update of resource %q with no actions",
			resourcePlan.Key.ValueString())
	}

	resourcePlan.Attributes = newAttributesModelsWithPlan(resourceRead.Attributes, resourcePlan.Attributes)
	resourcePlan.Name = types.StringValue(resourceRead.Name)
	resourcePlan.Description = types.StringPointerValue(resourceRead.Description)
	resourcePlan.Urn = types.StringPointerValue(resourceRead.Urn)
	resourcePlan.Actions = actionsFromAPI(resourceRead.Actions)
	resourcePlan.UpdatedAt = types.StringValue(resourceRead.UpdatedAt.String())
	resourcePlan.CreatedAt = types.StringValue(resourceRead.CreatedAt.String())
	resourcePlan.EnvironmentId = types.StringValue(resourceRead.EnvironmentID)
	resourcePlan.ProjectId = types.StringValue(resourceRead.ProjectID)
	resourcePlan.Id = types.StringValue(resourceRead.ID)
	resourcePlan.OrganizationId = types.StringValue(resourceRead.OrganizationID)

	return nil
}

// actionsFromAPI converts the actions the API returns for a resource. An action
// that the API returns without a name gets its key as the name.
func actionsFromAPI(read map[string]ActionBlockRead) map[string]actionsModel {
	actions := make(map[string]actionsModel, len(read))
	for actionKey, action := range read {
		name := types.StringValue(actionKey)
		if action.Name != nil {
			name = types.StringValue(*action.Name)
		}
		actions[actionKey] = actionsModel{
			Id:          types.StringValue(action.ID),
			Name:        name,
			Description: types.StringPointerValue(action.Description),
		}
	}
	return actions
}
