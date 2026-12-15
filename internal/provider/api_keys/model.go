package api_keys

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// apiKeyModel is the state of a permitio_api_key.
type apiKeyModel struct {
	Id          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	ObjectType  types.String `tfsdk:"object_type"`
	Project     types.String `tfsdk:"project"`
	Environment types.String `tfsdk:"environment"`
	AccessLevel types.String `tfsdk:"access_level"`
	Secret      types.String `tfsdk:"secret"`
	CreatedAt   types.String `tfsdk:"created_at"`
}

// label returns how diagnostics name the API key: by its name, which the
// configuration gives it, or else by its ID.
func (m apiKeyModel) label() string {
	if name := m.Name.ValueString(); name != "" {
		return name
	}
	return m.Id.ValueString()
}

// environmentKeyModel is the state of a data.permitio_environment_api_key.
type environmentKeyModel struct {
	Project     types.String `tfsdk:"project"`
	Environment types.String `tfsdk:"environment"`
	Id          types.String `tfsdk:"id"`
	Secret      types.String `tfsdk:"secret"`
}

// apiKeyCreate is the body of the request that creates an API key. It names the
// project and environment by ID, which the API takes there, and only those that
// the object type has. It has no owner type, so the API makes a member key.
type apiKeyCreate struct {
	OrganizationID string  `json:"organization_id"`
	Name           *string `json:"name,omitempty"`
	ObjectType     string  `json:"object_type"`
	AccessLevel    string  `json:"access_level"`
	ProjectID      string  `json:"project_id,omitempty"`
	EnvironmentID  string  `json:"environment_id,omitempty"`
}

// APIKeyRead is an API key as the API returns it, without what the provider does
// not manage, such as the member that created it and when it was last used. It is
// exported for apicoverage, which decodes the spec's answers into it.
type APIKeyRead struct {
	ID            string  `json:"id"`
	Name          *string `json:"name"`
	ObjectType    string  `json:"object_type"`
	AccessLevel   string  `json:"access_level"`
	ProjectID     *string `json:"project_id"`
	EnvironmentID *string `json:"environment_id"`
	Secret        *string `json:"secret"`
	CreatedAt     string  `json:"created_at"`
}

// ScopeObject is the part of a project or an environment that the resource reads.
// It is exported for apicoverage, which decodes the spec's answers into it.
type ScopeObject struct {
	ID  string `json:"id"`
	Key string `json:"key"`
	// ProjectID is the ID of an environment's project.
	ProjectID string `json:"project_id"`
}
