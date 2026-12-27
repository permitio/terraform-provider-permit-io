package resources

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

type ResourceClient struct {
	client *permit.Client
	// api sends the create, read and update requests, whose answers the provider
	// decodes into ResourceRead.
	api *apiclient.Client
}

func (d *ResourceClient) ResourceRead(ctx context.Context, data ResourceModel) (ResourceModel, error) {
	var resource ResourceRead
	err := d.api.Do(ctx, http.MethodGet, d.api.SchemaURL("resources", data.Key.ValueString()),
		nil, &resource)
	if err != nil {
		return ResourceModel{}, err
	}
	return resource.toModel(data)
}

// resourceCreate is the body of a request that creates a resource. The provider
// builds it instead of using the SDK's model, so that the v2 SDK's omitzero
// semantics do not drop an explicit empty urn or description: an optional string
// the configuration leaves out is sent as a nil pointer, which the request omits,
// and one set to the empty string is sent as "".
type resourceCreate struct {
	Key            string                           `json:"key"`
	Name           string                           `json:"name"`
	Urn            *string                          `json:"urn,omitempty"`
	Description    *string                          `json:"description,omitempty"`
	Actions        map[string]actionBlockCreate     `json:"actions"`
	Attributes     *map[string]attributeBlockCreate `json:"attributes,omitempty"`
	TypeAttributes map[string]any                   `json:"type_attributes,omitempty"`
}

// actionBlockCreate is an action of a resource create.
type actionBlockCreate struct {
	Name        *string        `json:"name,omitempty"`
	Description *string        `json:"description,omitempty"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

// attributeBlockCreate is an attribute of a resource create.
type attributeBlockCreate struct {
	Type        string  `json:"type"`
	Description *string `json:"description,omitempty"`
}

func (r *ResourceClient) ResourceCreate(ctx context.Context, resourcePlan *ResourceModel) error {
	attributes := resourcePlan.Attributes.toBlocks()
	actions := make(map[string]actionBlockCreate)
	for actionKey, action := range resourcePlan.Actions {
		actionAttributes, err := common.OptionalJSONObject(action.Attributes)
		if err != nil {
			return fmt.Errorf("the attributes of action %q: %w", actionKey, err)
		}
		actions[actionKey] = actionBlockCreate{
			Name:        action.Name.ValueStringPointer(),
			Description: action.Description.ValueStringPointer(),
			Attributes:  actionAttributes,
		}
	}
	typeAttributes, err := common.OptionalJSONObject(resourcePlan.TypeAttributes)
	if err != nil {
		return fmt.Errorf("the type attributes: %w", err)
	}
	body := resourceCreate{
		Key:            resourcePlan.Key.ValueString(),
		Name:           resourcePlan.Name.ValueString(),
		Urn:            common.KnownStringPointer(resourcePlan.Urn),
		Description:    common.KnownStringPointer(resourcePlan.Description),
		Actions:        actions,
		Attributes:     &attributes,
		TypeAttributes: typeAttributes,
	}
	var resourceRead ResourceRead
	err = r.api.Do(ctx, http.MethodPost, r.api.SchemaURL("resources"), body,
		&resourceRead)
	if err != nil {
		return err
	}
	if resourceRead.Actions == nil {
		return fmt.Errorf("the API answered the create of resource %q with no actions",
			resourcePlan.Key.ValueString())
	}
	created, err := resourceRead.toModel(*resourcePlan)
	if err != nil {
		return err
	}
	*resourcePlan = created
	return nil
}

// resourceUpdate is the body of a resource update. It sends the description of an
// action or an attribute as null, which the API reads as "clear it".
type resourceUpdate struct {
	Name           string                          `json:"name"`
	Urn            *string                         `json:"urn,omitempty"`
	Description    *string                         `json:"description,omitempty"`
	Actions        map[string]actionBlockUpdate    `json:"actions"`
	Attributes     map[string]attributeBlockUpdate `json:"attributes"`
	TypeAttributes common.ClearableJSONObject      `json:"type_attributes,omitzero"`
}

// actionBlockUpdate is an action of a resource update.
type actionBlockUpdate struct {
	Name        *string                    `json:"name,omitempty"`
	Description common.ClearableString     `json:"description,omitzero"`
	Attributes  common.ClearableJSONObject `json:"attributes,omitzero"`
}

// attributeBlockUpdate is an attribute of a resource update.
type attributeBlockUpdate struct {
	Type        string                 `json:"type"`
	Description common.ClearableString `json:"description,omitzero"`
}

// blockDescription returns the description to send for an action or attribute
// whose planned description is planned and whose description in the prior state
// is prior. The API keeps the description of an action or attribute whose
// description the request leaves out, so when the plan removes the description it
// is sent as null, which clears it. A description that neither has is left out.
func blockDescription(planned, prior types.String) common.ClearableString {
	switch {
	case !planned.IsNull():
		return common.ClearableStringOf(planned)
	case prior.IsNull():
		return common.ClearableString{}
	default:
		return common.ClearString()
	}
}

// ResourceUpdate sends the plan's resource. prior is the prior state. The API keeps
// the attributes when the request nulls them and deletes them all for an empty
// object, so when the plan has no attributes and the prior state has some, it
// sends {} to delete them. The type attributes and the attributes of an action are
// sent as planned: an empty object as null, which clears them, and null or unknown
// ones, which the configuration leaves out, are left out (see
// common.ClearableJSONObjectOf).
func (r *ResourceClient) ResourceUpdate(ctx context.Context, resourcePlan *ResourceModel,
	prior ResourceModel,
) error {
	actions := make(map[string]actionBlockUpdate, len(resourcePlan.Actions))
	for actionKey, action := range resourcePlan.Actions {
		// An action the prior state lacks has a null description.
		priorAction := prior.Actions[actionKey]
		actionAttributes, err := common.ClearableJSONObjectOf(action.Attributes)
		if err != nil {
			return fmt.Errorf("the attributes of action %q: %w", actionKey, err)
		}
		actions[actionKey] = actionBlockUpdate{
			Name:        action.Name.ValueStringPointer(),
			Description: blockDescription(action.Description, priorAction.Description),
			Attributes:  actionAttributes,
		}
	}
	var attributes map[string]attributeBlockUpdate
	if resourcePlan.Attributes != nil || len(prior.Attributes) > 0 {
		attributes = make(map[string]attributeBlockUpdate, len(resourcePlan.Attributes))
	}
	for attributeKey, attribute := range resourcePlan.Attributes {
		attributes[attributeKey] = attributeBlockUpdate{
			Type: attribute.Type.ValueString(),
			Description: blockDescription(attribute.Description,
				prior.Attributes[attributeKey].Description),
		}
	}
	typeAttributes, err := common.ClearableJSONObjectOf(resourcePlan.TypeAttributes)
	if err != nil {
		return fmt.Errorf("the type attributes: %w", err)
	}
	body := resourceUpdate{
		Name:           resourcePlan.Name.ValueString(),
		Urn:            common.KnownStringPointer(resourcePlan.Urn),
		Description:    common.KnownStringPointer(resourcePlan.Description),
		Actions:        actions,
		Attributes:     attributes,
		TypeAttributes: typeAttributes,
	}
	var resourceRead ResourceRead
	err = r.api.Do(ctx, http.MethodPatch, r.api.SchemaURL("resources",
		resourcePlan.Key.ValueString()), body, &resourceRead)
	if err != nil {
		return err
	}
	if resourceRead.Actions == nil {
		return fmt.Errorf("the API answered the update of resource %q with no actions",
			resourcePlan.Key.ValueString())
	}
	updated, err := resourceRead.toModel(*resourcePlan)
	if err != nil {
		return err
	}
	*resourcePlan = updated
	return nil
}

// toModel returns the model of the resource the API answered with. prior is the
// plan, the prior state or the data source's configuration, from which the model
// takes what the API's answer leaves open: see actionsFromAPI,
// newAttributesModelsWithPlan and, for the type attributes,
// common.OptionalJSONObjectValue. The actions are nil when the answer has none.
func (r ResourceRead) toModel(prior ResourceModel) (ResourceModel, error) {
	var actions map[string]actionsModel
	if r.Actions != nil {
		var err error
		actions, err = actionsFromAPI(r.Actions, prior.Actions)
		if err != nil {
			return ResourceModel{}, err
		}
	}
	typeAttributes, err := common.OptionalJSONObjectValue(r.TypeAttributes,
		prior.TypeAttributes)
	if err != nil {
		return ResourceModel{}, fmt.Errorf("encoding the type attributes: %w", err)
	}
	return ResourceModel{
		Id:             types.StringValue(r.ID),
		OrganizationId: types.StringValue(r.OrganizationID),
		ProjectId:      types.StringValue(r.ProjectID),
		EnvironmentId:  types.StringValue(r.EnvironmentID),
		CreatedAt:      types.StringValue(r.CreatedAt.String()),
		UpdatedAt:      types.StringValue(r.UpdatedAt.String()),
		Key:            types.StringValue(r.Key),
		Name:           types.StringValue(r.Name),
		Urn:            types.StringPointerValue(r.Urn),
		Description:    types.StringPointerValue(r.Description),
		Actions:        actions,
		Attributes:     newAttributesModelsWithPlan(r.Attributes, prior.Attributes),
		TypeAttributes: typeAttributes,
	}, nil
}

// actionsFromAPI converts the actions the API returns for a resource. An action
// that the API returns without a name gets its key as the name. prior holds the
// actions of the plan, the prior state or the data source's configuration, whose
// attributes an action keeps when the API holds the same attributes (see
// common.OptionalJSONObjectValue).
func actionsFromAPI(read map[string]ActionBlockRead, prior map[string]actionsModel) (
	map[string]actionsModel, error,
) {
	actions := make(map[string]actionsModel, len(read))
	for actionKey, action := range read {
		name := types.StringValue(actionKey)
		if action.Name != nil {
			name = types.StringValue(*action.Name)
		}
		// An action prior lacks has null attributes.
		attributes, err := common.OptionalJSONObjectValue(action.Attributes,
			prior[actionKey].Attributes)
		if err != nil {
			return nil, fmt.Errorf("encoding the attributes of action %q: %w", actionKey, err)
		}
		actions[actionKey] = actionsModel{
			Id:          types.StringValue(action.ID),
			Name:        name,
			Description: types.StringPointerValue(action.Description),
			Attributes:  attributes,
		}
	}
	return actions, nil
}
