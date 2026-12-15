package projects

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// projectModel is the state of a permitio_project.
type projectModel struct {
	Id             types.String `tfsdk:"id"`
	Key            types.String `tfsdk:"key"`
	Name           types.String `tfsdk:"name"`
	Description    types.String `tfsdk:"description"`
	UrnNamespace   types.String `tfsdk:"urn_namespace"`
	OrganizationId types.String `tfsdk:"organization_id"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

// projectCreate is the body of the request that creates a project. A description
// or URN namespace left out of the configuration is left out of it. It never has
// settings or active_policy_repo_id, which the resource does not manage.
type projectCreate struct {
	Key          string  `json:"key"`
	Name         string  `json:"name"`
	Description  *string `json:"description,omitempty"`
	UrnNamespace *string `json:"urn_namespace,omitempty"`
	// InitialEnvironments is an array of length zero, which always encodes as []:
	// without it, the API adds a development and a production environment to the
	// project, which Terraform would not manage.
	InitialEnvironments [0]struct{} `json:"initial_environments"`
}

// projectUpdate is the body of the request that updates a project. The API
// overwrites each field the body has, so it has them all: a description left out of
// the configuration is sent as null, which clears it. It never has settings or
// active_policy_repo_id, which the API then keeps.
type projectUpdate struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// projectRead is a project as the API returns it, without the settings and
// active_policy_repo_id, which the resource does not manage.
type projectRead struct {
	ID             string  `json:"id"`
	Key            string  `json:"key"`
	Name           string  `json:"name"`
	Description    *string `json:"description"`
	UrnNamespace   *string `json:"urn_namespace"`
	OrganizationID string  `json:"organization_id"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
}

// toModel returns the model of the project the API answered with.
func (p projectRead) toModel() projectModel {
	return projectModel{
		Id:             types.StringValue(p.ID),
		Key:            types.StringValue(p.Key),
		Name:           types.StringValue(p.Name),
		Description:    types.StringPointerValue(p.Description),
		UrnNamespace:   types.StringPointerValue(p.UrnNamespace),
		OrganizationId: types.StringValue(p.OrganizationID),
		CreatedAt:      types.StringValue(p.CreatedAt),
		UpdatedAt:      types.StringValue(p.UpdatedAt),
	}
}
