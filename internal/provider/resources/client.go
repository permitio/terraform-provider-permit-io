package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	permitErrors "github.com/permitio/permit-golang/pkg/errors"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/permit-golang/pkg/permit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// unreadableTypes are the attribute types Permit has that the SDK cannot decode, so
// the provider cannot read a resource with an attribute of one of them: known issue
// K1 in the provider's version 1 upgrade guide.
var unreadableTypes = []string{"object", "object_array"}

type ResourceClient struct {
	client *permit.Client
}

func (d *ResourceClient) ResourceRead(ctx context.Context, data ResourceModel) (ResourceModel, error) {
	resource, err := d.client.Api.Resources.Get(ctx, data.Key.ValueString())
	if err != nil {
		return ResourceModel{}, explainUnreadableAttribute(err)
	}

	var (
		actions    map[string]actionsModel
		attributes attributesModel
	)

	if resource.Actions != nil {
		actions = actionsFromSDK(*resource.Actions)
	}
	attributes = newAttributesModelsFromSDKWithPlan(resource.Attributes, data.Attributes)

	state := ResourceModel{
		Id:             types.StringValue(resource.Id),
		OrganizationId: types.StringValue(resource.OrganizationId),
		ProjectId:      types.StringValue(resource.ProjectId),
		EnvironmentId:  types.StringValue(resource.EnvironmentId),
		CreatedAt:      types.StringValue(resource.CreatedAt.String()),
		UpdatedAt:      types.StringValue(resource.UpdatedAt.String()),
		Key:            types.StringValue(resource.Key),
		Name:           types.StringValue(resource.Name),
		Urn:            types.StringPointerValue(resource.Urn),
		Description:    types.StringPointerValue(resource.Description),
		Actions:        actions,
		Attributes:     attributes,
	}
	return state, nil
}

// explainUnreadableAttribute returns err, the error of reading a resource, or, when
// the answer has an attribute whose type is in unreadableTypes, which the SDK
// failed to decode, an error that names the attribute, the known issue and what to
// do. It decides from the types in the answer's body, not from the SDK's message.
func explainUnreadableAttribute(err error) error {
	var permitErr permitErrors.PermitError
	if !errors.As(err, &permitErr) {
		return err
	}
	var resource struct {
		Attributes map[string]struct {
			Type string `json:"type"`
		} `json:"attributes"`
	}
	if json.Unmarshal([]byte(permitErr.ResponseBody), &resource) != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(resource.Attributes)) {
		attributeType := resource.Attributes[key].Type
		if slices.Contains(unreadableTypes, attributeType) {
			return fmt.Errorf("its attribute %q has type %q in Permit, which this version of "+
				"the provider cannot read yet (known issue K1 in the provider's version 1 "+
				"upgrade guide). Manage this resource outside Terraform: remove it from the "+
				"configuration, and from the state with terraform state rm if the state "+
				"holds it", key, attributeType)
		}
	}
	return err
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
	resourceRead, err := r.client.Api.Resources.Create(ctx, resourceCreate)
	if err != nil {
		return err
	}
	if resourceRead.Actions == nil {
		return fmt.Errorf("the API answered the create of resource %q with no actions",
			resourcePlan.Key.ValueString())
	}
	resourcePlan.Actions = actionsFromSDK(*resourceRead.Actions)
	resourcePlan.Attributes = newAttributesModelsFromSDKWithPlan(resourceRead.Attributes, resourcePlan.Attributes)
	resourcePlan.Urn = types.StringPointerValue(resourceRead.Urn)
	resourcePlan.Description = types.StringPointerValue(resourceRead.Description)
	resourcePlan.CreatedAt = types.StringValue(resourceRead.CreatedAt.String())
	resourcePlan.UpdatedAt = types.StringValue(resourceRead.UpdatedAt.String())
	resourcePlan.Id = types.StringValue(resourceRead.Id)
	resourcePlan.OrganizationId = types.StringValue(resourceRead.OrganizationId)
	resourcePlan.ProjectId = types.StringValue(resourceRead.ProjectId)
	resourcePlan.EnvironmentId = types.StringValue(resourceRead.EnvironmentId)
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
	resourceRead, err := r.client.Api.Resources.Update(ctx, resourcePlan.Key.ValueString(), resourceUpdate)
	if err != nil {
		return err
	}
	if resourceRead.Actions == nil {
		return fmt.Errorf("the API answered the update of resource %q with no actions",
			resourcePlan.Key.ValueString())
	}

	resourcePlan.Attributes = newAttributesModelsFromSDKWithPlan(resourceRead.Attributes, resourcePlan.Attributes)
	resourcePlan.Name = types.StringValue(resourceRead.Name)
	resourcePlan.Description = types.StringPointerValue(resourceRead.Description)
	resourcePlan.Urn = types.StringPointerValue(resourceRead.Urn)
	resourcePlan.Actions = actionsFromSDK(*resourceRead.Actions)
	resourcePlan.UpdatedAt = types.StringValue(resourceRead.UpdatedAt.String())
	resourcePlan.CreatedAt = types.StringValue(resourceRead.CreatedAt.String())
	resourcePlan.EnvironmentId = types.StringValue(resourceRead.EnvironmentId)
	resourcePlan.ProjectId = types.StringValue(resourceRead.ProjectId)
	resourcePlan.Id = types.StringValue(resourceRead.Id)
	resourcePlan.OrganizationId = types.StringValue(resourceRead.OrganizationId)

	return nil
}

// actionsFromSDK converts the actions the API returns for a resource. An action
// that the API returns without a name gets its key as the name.
func actionsFromSDK(read map[string]models.ActionBlockRead) map[string]actionsModel {
	actions := make(map[string]actionsModel, len(read))
	for actionKey, action := range read {
		name := types.StringValue(actionKey)
		if action.Name != nil {
			name = types.StringValue(*action.Name)
		}
		actions[actionKey] = actionsModel{
			Id:          types.StringValue(action.Id),
			Name:        name,
			Description: types.StringPointerValue(action.Description),
		}
	}
	return actions
}
