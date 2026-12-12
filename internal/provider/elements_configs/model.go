package elements_configs

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// elementsConfigModel is the state of a permitio_elements_config.
type elementsConfigModel struct {
	Id                 types.String         `tfsdk:"id"`
	OrganizationId     types.String         `tfsdk:"organization_id"`
	ProjectId          types.String         `tfsdk:"project_id"`
	EnvironmentId      types.String         `tfsdk:"environment_id"`
	Key                types.String         `tfsdk:"key"`
	Name               types.String         `tfsdk:"name"`
	ElementsType       types.String         `tfsdk:"elements_type"`
	Settings           jsontypes.Normalized `tfsdk:"settings"`
	EmailNotifications types.Bool           `tfsdk:"email_notifications"`
	RolesToLevels      types.Map            `tfsdk:"roles_to_levels"`
	Webhook            types.Object         `tfsdk:"webhook"`
	IsActive           types.Bool           `tfsdk:"is_active"`
}

// webhookModel is the webhook of a permitio_elements_config.
type webhookModel struct {
	URL         types.String `tfsdk:"url"`
	BearerToken types.String `tfsdk:"bearer_token"`
}

// webhookAttributeTypes are the attribute types of webhookModel.
var webhookAttributeTypes = map[string]attr.Type{
	"url":          types.StringType,
	"bearer_token": types.StringType,
}

// ConfigRead is an Elements config as the API returns it. The API never returns the
// webhook's bearer token. It is exported for apicoverage, which decodes the spec's
// answers into it.
type ConfigRead struct {
	ID                 string                 `json:"id"`
	Key                string                 `json:"key"`
	Name               string                 `json:"name"`
	ElementsType       string                 `json:"elements_type"`
	Settings           map[string]any         `json:"settings"`
	EmailNotifications bool                   `json:"email_notifications"`
	IsActive           bool                   `json:"is_active"`
	RolesToLevels      map[string][]LevelRole `json:"roles_to_levels"`
	Webhook            *WebhookRead           `json:"webhook"`
	OrganizationID     string                 `json:"organization_id"`
	ProjectID          string                 `json:"project_id"`
	EnvironmentID      string                 `json:"environment_id"`
}

// LevelRole is a role that an Elements config lists at a permission level.
type LevelRole struct {
	Key string `json:"key"`
}

// WebhookRead is the webhook of an Elements config as the API returns it.
type WebhookRead struct {
	URL string `json:"url"`
}

// configCreate is the body of the request that creates an Elements config.
type configCreate struct {
	Key string `json:"key"`
	configFields
}

// configFields are the fields of an Elements config that a request sets: all of
// them on create, and on update too, because the API's update writes each field
// the request leaves out, such as false for email_notifications. Settings and
// roles_to_levels are never null. The webhook is left out when the configuration
// has none; an update cannot remove it.
type configFields struct {
	Name               string              `json:"name"`
	ElementsType       string              `json:"elements_type"`
	Settings           map[string]any      `json:"settings"`
	EmailNotifications bool                `json:"email_notifications"`
	RolesToLevels      map[string][]string `json:"roles_to_levels"`
	Webhook            *webhookRequest     `json:"webhook,omitempty"`
}

// webhookRequest is the webhook of a request. It has both fields, a bearer token
// left out of the configuration as null, so that an update clears it.
type webhookRequest struct {
	URL         string  `json:"url"`
	BearerToken *string `json:"bearer_token"`
}

// requestFields returns the fields of plan as a request sends them. prior is the
// roles_to_levels of the state, or null on create: each role it has that plan does
// not is sent at UNCONFIGURED, because the API only adds and moves roles.
func requestFields(ctx context.Context, plan elementsConfigModel, prior types.Map) (
	configFields, error,
) {
	settings, err := requestSettings(plan.Settings)
	if err != nil {
		return configFields{}, err
	}
	levels, err := requestLevels(ctx, plan.RolesToLevels, prior)
	if err != nil {
		return configFields{}, err
	}
	fields := configFields{
		Name:               plan.Name.ValueString(),
		ElementsType:       plan.ElementsType.ValueString(),
		Settings:           settings,
		EmailNotifications: plan.EmailNotifications.ValueBool(),
		RolesToLevels:      levels,
	}
	if !plan.Webhook.IsNull() && !plan.Webhook.IsUnknown() {
		var webhook webhookModel
		diags := plan.Webhook.As(ctx, &webhook, basetypes.ObjectAsOptions{})
		if diags.HasError() {
			return configFields{}, fmt.Errorf("reading the webhook: %v", diags)
		}
		fields.Webhook = &webhookRequest{
			URL:         webhook.URL.ValueString(),
			BearerToken: webhook.BearerToken.ValueStringPointer(),
		}
	}
	return fields, nil
}

// toModel returns the model of the Elements config the API answered with. prior is
// the plan or the prior state: the model keeps its settings when the API holds the
// same ones (see settingsValue), its empty roles_to_levels and settings, and its
// bearer token, which the API never returns.
func (c ConfigRead) toModel(ctx context.Context, prior elementsConfigModel) (
	elementsConfigModel, error,
) {
	settings, err := settingsValue(c.Settings, prior.Settings)
	if err != nil {
		return elementsConfigModel{}, fmt.Errorf("encoding the settings: %w", err)
	}
	levels, err := levelsValue(ctx, c.RolesToLevels, prior.RolesToLevels)
	if err != nil {
		return elementsConfigModel{}, err
	}
	webhook, err := c.webhookValue(ctx, prior.Webhook)
	if err != nil {
		return elementsConfigModel{}, err
	}
	return elementsConfigModel{
		Id:                 types.StringValue(c.ID),
		OrganizationId:     types.StringValue(c.OrganizationID),
		ProjectId:          types.StringValue(c.ProjectID),
		EnvironmentId:      types.StringValue(c.EnvironmentID),
		Key:                types.StringValue(c.Key),
		Name:               types.StringValue(c.Name),
		ElementsType:       types.StringValue(c.ElementsType),
		Settings:           settings,
		EmailNotifications: types.BoolValue(c.EmailNotifications),
		RolesToLevels:      levels,
		Webhook:            webhook,
		IsActive:           types.BoolValue(c.IsActive),
	}, nil
}

// webhookValue returns the webhook the API answered with, with the bearer token of
// prior, the webhook of the plan or the prior state. It is null when the API has
// no webhook.
func (c ConfigRead) webhookValue(ctx context.Context, prior types.Object) (types.Object, error) {
	if c.Webhook == nil {
		return types.ObjectNull(webhookAttributeTypes), nil
	}
	token := types.StringNull()
	if !prior.IsNull() && !prior.IsUnknown() {
		var priorWebhook webhookModel
		diags := prior.As(ctx, &priorWebhook, basetypes.ObjectAsOptions{})
		if diags.HasError() {
			return types.Object{}, fmt.Errorf("reading the prior webhook: %v", diags)
		}
		token = priorWebhook.BearerToken
	}
	webhook, diags := types.ObjectValueFrom(ctx, webhookAttributeTypes, webhookModel{
		URL:         types.StringValue(c.Webhook.URL),
		BearerToken: token,
	})
	if diags.HasError() {
		return types.Object{}, fmt.Errorf("encoding the webhook: %v", diags)
	}
	return webhook, nil
}
