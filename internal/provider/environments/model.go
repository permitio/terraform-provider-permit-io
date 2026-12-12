package environments

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// environmentModel is the state of a permitio_environment.
type environmentModel struct {
	Id               types.String `tfsdk:"id"`
	Project          types.String `tfsdk:"project"`
	Key              types.String `tfsdk:"key"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	CustomBranchName types.String `tfsdk:"custom_branch_name"`
	OrganizationId   types.String `tfsdk:"organization_id"`
	ProjectId        types.String `tfsdk:"project_id"`
	CreatedAt        types.String `tfsdk:"created_at"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
}

// projectRef returns how the requests name the environment's project: by the ID
// the API gave, or else, before the first read of an imported environment, as the
// project argument names it.
func (m environmentModel) projectRef() string {
	if id := m.ProjectId.ValueString(); id != "" {
		return id
	}
	return m.Project.ValueString()
}

// environmentCreate is the body of the request that creates an environment. A
// description or custom branch name left out of the configuration is left out of
// it. It never has settings or jwks, which the resource does not manage.
type environmentCreate struct {
	Key              string  `json:"key"`
	Name             string  `json:"name"`
	Description      *string `json:"description,omitempty"`
	CustomBranchName *string `json:"custom_branch_name,omitempty"`
}

// environmentUpdate is the body of the request that updates an environment. The
// API overwrites each field the body has, so it has them all: a description or
// custom branch name left out of the configuration is sent as null, which clears
// it. It never has settings or jwks, which the API then keeps.
type environmentUpdate struct {
	Name             string  `json:"name"`
	Description      *string `json:"description"`
	CustomBranchName *string `json:"custom_branch_name"`
}

// environmentRead is an environment as the API returns it, without the settings
// and jwks, which the resource does not manage.
type environmentRead struct {
	ID               string  `json:"id"`
	Key              string  `json:"key"`
	Name             string  `json:"name"`
	Description      *string `json:"description"`
	CustomBranchName *string `json:"custom_branch_name"`
	OrganizationID   string  `json:"organization_id"`
	ProjectID        string  `json:"project_id"`
	CreatedAt        string  `json:"created_at"`
	UpdatedAt        string  `json:"updated_at"`
}

// toModel returns the model of the environment the API answered with. project is
// the project argument of the plan or the prior state, which the API does not
// return: the configuration may name the project by key or by ID.
func (e environmentRead) toModel(project types.String) environmentModel {
	return environmentModel{
		Id:               types.StringValue(e.ID),
		Project:          project,
		Key:              types.StringValue(e.Key),
		Name:             types.StringValue(e.Name),
		Description:      types.StringPointerValue(e.Description),
		CustomBranchName: types.StringPointerValue(e.CustomBranchName),
		OrganizationId:   types.StringValue(e.OrganizationID),
		ProjectId:        types.StringValue(e.ProjectID),
		CreatedAt:        types.StringValue(e.CreatedAt),
		UpdatedAt:        types.StringValue(e.UpdatedAt),
	}
}
