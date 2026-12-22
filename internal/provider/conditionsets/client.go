package conditionsets

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/types"
	permit "github.com/permitio/permit-golang/v2"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// userSetModel holds the attributes of a user set, which a resource set has too.
type userSetModel struct {
	Id             types.String         `tfsdk:"id"`
	OrganizationId types.String         `tfsdk:"organization_id"`
	ProjectId      types.String         `tfsdk:"project_id"`
	EnvironmentId  types.String         `tfsdk:"environment_id"`
	Key            types.String         `tfsdk:"key"`
	Name           types.String         `tfsdk:"name"`
	Description    types.String         `tfsdk:"description"`
	Conditions     jsontypes.Normalized `tfsdk:"conditions"`
	ParentId       types.String         `tfsdk:"parent_id"`
	RenderIssue    types.Object         `tfsdk:"render_issue"`
}

// ConditionSetModel holds a user set or a resource set. A user set has no
// resource attribute, so its Resource stays null.
type ConditionSetModel struct {
	userSetModel
	Resource types.String `tfsdk:"resource"`
}

type ConditionSetClient struct {
	client *permit.Client
	// api sends the create, read and update requests, whose answers the provider
	// decodes into ConditionSetRead: the answer holds the resource of a resource
	// set with its attributes, and the SDK cannot decode a resource with an
	// attribute of type object or object_array.
	api *apiclient.Client
}

// ConditionSetRead is a condition set as the API returns it. It is exported for
// apicoverage, which decodes the spec's answers into it.
type ConditionSetRead struct {
	Key string `json:"key"`
	// Type is nil when the API leaves it out, as it does for a user set.
	Type           *string `json:"type"`
	ID             string  `json:"id"`
	OrganizationID string  `json:"organization_id"`
	ProjectID      string  `json:"project_id"`
	EnvironmentID  string  `json:"environment_id"`
	// Resource is the resource of a resource set, and nil for a user set.
	Resource    *conditionSetResourceRead `json:"resource"`
	Name        string                    `json:"name"`
	Description *string                   `json:"description"`
	Conditions  map[string]any            `json:"conditions"`
	ParentID    *string                   `json:"parent_id"`
	// RenderIssue is nil when Permit knows of no issue with this version of the set.
	// It finds one shortly after a change, so the answer to a create or an update that
	// changes the policy has none yet.
	RenderIssue *renderIssueRead `json:"render_issue"`
}

// conditionSetResourceRead is the resource of a resource set, of which the
// provider reads only the ID and the key.
type conditionSetResourceRead struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// get returns the condition set with the key or ID ident, as the API returns it.
func (c *ConditionSetClient) get(ctx context.Context, ident string) (*ConditionSetRead, error) {
	var conditionSet ConditionSetRead
	err := c.api.Do(ctx, http.MethodGet, c.api.SchemaURL("condition_sets", ident), nil,
		&conditionSet)
	if err != nil {
		return nil, err
	}
	return &conditionSet, nil
}

// conditionSetTypes gives the name of each type of condition set and the
// resource type that manages it.
var conditionSetTypes = map[models.ConditionSetType]struct{ name, resourceType string }{
	models.ConditionSetTypeUserSet:     {name: "user set", resourceType: "permitio_user_set"},
	models.ConditionSetTypeResourceSet: {name: "resource set", resourceType: "permitio_resource_set"},
}

// wrongTypeError is the error of a read that finds a condition set of another
// type than the one the resource type manages, such as a resource set imported
// as a user set.
type wrongTypeError struct {
	key       string
	want, got models.ConditionSetType
}

func (e wrongTypeError) Error() string {
	want, got := conditionSetTypes[e.want], conditionSetTypes[e.got]
	if got.name == "" {
		return fmt.Sprintf("The condition set %q has the type %q, so %s cannot manage it.",
			e.key, e.got, want.resourceType)
	}
	return fmt.Sprintf("The condition set %q is a %s, not a %s, so %s cannot manage it. "+
		"Import it as %s instead; if it is in the state already, remove it with "+
		"terraform state rm first.", e.key, got.name, want.name, want.resourceType,
		got.resourceType)
}

// Read reads the condition set with the key, or the ID when the key is null, of
// data. It fails with a wrongTypeError when the set is not of conditionSetType.
func (c *ConditionSetClient) Read(ctx context.Context, conditionSetType models.ConditionSetType,
	data ConditionSetModel,
) (ConditionSetModel, error) {
	var keyOrId string

	if data.Key.IsNull() {
		keyOrId = data.Id.ValueString()
	} else {
		keyOrId = data.Key.ValueString()
	}

	conditionSet, err := c.get(ctx, keyOrId)

	if err != nil {
		return ConditionSetModel{}, err
	}

	setType := typeOf(conditionSet)
	if setType != conditionSetType {
		return ConditionSetModel{}, wrongTypeError{
			key: conditionSet.Key, want: conditionSetType, got: setType,
		}
	}

	conditions, err := common.JSONObjectValue(conditionSet.Conditions, data.Conditions)
	if err != nil {
		return ConditionSetModel{}, fmt.Errorf("conditions: %w", err)
	}

	// Handle resource: if API returns null, keep it null to maintain consistency.
	// The API returns the resource's key; keep its ID where the state has that,
	// so that naming the resource by ID does not plan an update on every plan.
	var resource types.String
	switch {
	case conditionSet.Resource == nil:
		resource = types.StringPointerValue(nil)
	case data.Resource.ValueString() == conditionSet.Resource.ID:
		resource = data.Resource
	default:
		resource = types.StringValue(conditionSet.Resource.Key)
	}

	description := descriptionValue(conditionSet.Description, data.Description)

	state := ConditionSetModel{
		userSetModel: userSetModel{
			Id:             types.StringValue(conditionSet.ID),
			OrganizationId: types.StringValue(conditionSet.OrganizationID),
			ProjectId:      types.StringValue(conditionSet.ProjectID),
			EnvironmentId:  types.StringValue(conditionSet.EnvironmentID),
			Key:            types.StringValue(conditionSet.Key),
			Name:           types.StringValue(conditionSet.Name),
			Description:    description,
			ParentId:       types.StringPointerValue(conditionSet.ParentID),
			Conditions:     conditions,
			RenderIssue:    renderIssueValue(conditionSet.RenderIssue),
		},
		Resource: resource,
	}

	return state, nil
}

// typeOf returns the type of a condition set the API answered with. The API
// leaves out the type of a user set, its default.
func typeOf(conditionSet *ConditionSetRead) models.ConditionSetType {
	if conditionSet.Type == nil {
		return models.ConditionSetTypeUserSet
	}
	return models.ConditionSetType(*conditionSet.Type)
}

// NamesSetResource reports whether resource, the ID or the key of a resource,
// names the resource of the resource set with this key.
func (c *ConditionSetClient) NamesSetResource(ctx context.Context, setKey, resource string,
) (bool, error) {
	conditionSet, err := c.get(ctx, setKey)
	if err != nil {
		return false, err
	}
	current := conditionSet.Resource
	return current != nil && (resource == current.ID || resource == current.Key), nil
}

// conditionSetCreate is the body of a condition set create. Unlike the SDK's
// model, its resource_id and parent_id are plain strings, as the API takes them,
// and it leaves the description out the way the provider did with the SDK's
// *string.
type conditionSetCreate struct {
	Key         string         `json:"key"`
	Type        string         `json:"type,omitempty"`
	ResourceID  *string        `json:"resource_id,omitempty"`
	Name        string         `json:"name"`
	Description *string        `json:"description,omitempty"`
	Conditions  map[string]any `json:"conditions,omitempty"`
	ParentID    *string        `json:"parent_id,omitempty"`
}

func (c *ConditionSetClient) Create(ctx context.Context, conditionSetType models.ConditionSetType, conditionSetPlan *ConditionSetModel) error {
	conditions, err := common.DecodeJSONObject(conditionSetPlan.Conditions.ValueString())
	if err != nil {
		return fmt.Errorf("conditions: %w", err)
	}

	create := conditionSetCreate{
		Key:         conditionSetPlan.Key.ValueString(),
		Name:        conditionSetPlan.Name.ValueString(),
		Description: common.KnownStringPointer(conditionSetPlan.Description),
		Type:        string(conditionSetType),
		Conditions:  conditions,
	}

	if !conditionSetPlan.Resource.IsNull() {
		resourceID := conditionSetPlan.Resource.ValueString()
		create.ResourceID = &resourceID
	}

	// Only set parent_id if it's not null and not empty
	if !conditionSetPlan.ParentId.IsNull() && conditionSetPlan.ParentId.ValueString() != "" {
		parentID := conditionSetPlan.ParentId.ValueString()
		create.ParentID = &parentID
	}

	var conditionSetRead ConditionSetRead
	err = c.api.Do(ctx, http.MethodPost, c.api.SchemaURL("condition_sets"), create,
		&conditionSetRead)
	if err != nil {
		return err
	}

	conditionSetPlan.Description = descriptionValue(conditionSetRead.Description,
		conditionSetPlan.Description)
	conditionSetPlan.ParentId = types.StringPointerValue(conditionSetRead.ParentID)
	conditionSetPlan.Id = types.StringValue(conditionSetRead.ID)
	conditionSetPlan.OrganizationId = types.StringValue(conditionSetRead.OrganizationID)
	conditionSetPlan.ProjectId = types.StringValue(conditionSetRead.ProjectID)
	conditionSetPlan.EnvironmentId = types.StringValue(conditionSetRead.EnvironmentID)
	conditionSetPlan.RenderIssue = renderIssueValue(conditionSetRead.RenderIssue)

	return nil
}

// conditionSetUpdate is the body of a condition set update. Unlike the SDK's
// model, it can send parent_id as null, which detaches the set from its parent.
type conditionSetUpdate struct {
	Name        *string                `json:"name,omitempty"`
	Description *string                `json:"description,omitempty"`
	Conditions  map[string]any         `json:"conditions,omitzero"`
	ParentID    common.ClearableString `json:"parent_id,omitzero"`
}

// parentIDValue returns the parent_id to send for a set whose planned parent is
// planned and whose parent in the prior state is prior: the planned parent, or
// null when the plan removes the parent the prior state has, which detaches the
// set. A parent that neither has is left out. An empty parent_id counts as none.
func parentIDValue(planned, prior types.String) common.ClearableString {
	switch {
	case planned.ValueString() != "":
		return common.ClearableStringOf(planned)
	case prior.ValueString() == "":
		return common.ClearableString{}
	default:
		return common.ClearString()
	}
}

// Update sends the plan's set. priorParent is the parent_id of the prior state.
func (c *ConditionSetClient) Update(ctx context.Context, conditionSetPlan *ConditionSetModel,
	priorParent types.String,
) error {
	conditions, err := common.DecodeJSONObject(conditionSetPlan.Conditions.ValueString())
	if err != nil {
		return fmt.Errorf("conditions: %w", err)
	}

	// A description the configuration leaves out is sent as "", which clears it:
	// the API keeps the description when the request leaves it out.
	description := conditionSetPlan.Description.ValueString()
	csUpdate := conditionSetUpdate{
		Name:        conditionSetPlan.Name.ValueStringPointer(),
		Description: &description,
		Conditions:  conditions,
		ParentID:    parentIDValue(conditionSetPlan.ParentId, priorParent),
	}

	var conditionSetRead ConditionSetRead
	err = c.api.Do(ctx, http.MethodPatch,
		c.api.SchemaURL("condition_sets", conditionSetPlan.Key.ValueString()), csUpdate,
		&conditionSetRead)
	if err != nil {
		return err
	}

	updatedConditions, err := common.JSONObjectValue(conditionSetRead.Conditions,
		conditionSetPlan.Conditions)
	if err != nil {
		return fmt.Errorf("conditions: %w", err)
	}

	conditionSetPlan.Name = types.StringValue(conditionSetRead.Name)
	conditionSetPlan.Description = descriptionValue(conditionSetRead.Description,
		conditionSetPlan.Description)
	conditionSetPlan.ParentId = types.StringPointerValue(conditionSetRead.ParentID)
	conditionSetPlan.EnvironmentId = types.StringValue(conditionSetRead.EnvironmentID)
	conditionSetPlan.ProjectId = types.StringValue(conditionSetRead.ProjectID)
	conditionSetPlan.Id = types.StringValue(conditionSetRead.ID)
	conditionSetPlan.OrganizationId = types.StringValue(conditionSetRead.OrganizationID)
	conditionSetPlan.Conditions = updatedConditions
	conditionSetPlan.RenderIssue = renderIssueValue(conditionSetRead.RenderIssue)

	return nil
}

func (c *ConditionSetClient) Delete(ctx context.Context, key string) error {
	return c.client.ConditionSets.Delete(ctx, key)
}

// descriptionValue returns the description of a condition set that the API
// answered with, where prior is the description of the plan or the prior state.
// The provider clears a description by sending "", so when the API answers with
// no description or "", the value keeps a null or "" that prior has.
func descriptionValue(api *string, prior types.String) types.String {
	if (api == nil || *api == "") && (prior.IsNull() || prior.Equal(types.StringValue(""))) {
		return prior
	}
	return types.StringPointerValue(api)
}
