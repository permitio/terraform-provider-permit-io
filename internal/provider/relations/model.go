package relations

import (
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
)

type relationModel struct {
	Id             types.String `tfsdk:"id"`
	Key            types.String `tfsdk:"key"`
	Name           types.String `tfsdk:"name"`
	Description    types.String `tfsdk:"description"`
	EnvironmentId  types.String `tfsdk:"environment_id"`
	ProjectId      types.String `tfsdk:"project_id"`
	OrganizationId types.String `tfsdk:"organization_id"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`

	SubjectResource   types.String `tfsdk:"subject_resource"`
	ObjectResource    types.String `tfsdk:"object_resource"`
	SubjectResourceId types.String `tfsdk:"subject_resource_id"`
	ObjectResourceId  types.String `tfsdk:"object_resource_id"`
}

var invalidModel = relationModel{}

// relationRead is a relation as the API answers. The provider decodes the answer into
// it, not into the SDK's models.RelationRead alone, because that model reads a
// relation with no description and one whose description is "" alike as "", while the
// state of a relation whose description is "" must hold "" after an import, where no
// prior description tells the two apart. Description shadows the model's field, so
// the answer's null stays nil and its "" stays "".
type relationRead struct {
	models.RelationRead
	Description *string `json:"description"`
}

func tfModelFromSDK(m relationRead, priorDescription types.String) relationModel {
	r := relationModel{}
	r.Id = types.StringValue(m.ID)
	r.Key = types.StringValue(m.Key)
	r.Name = types.StringValue(m.Name)
	r.Description = descriptionValue(m.Description, priorDescription)
	r.SubjectResourceId = types.StringValue(m.SubjectResourceID)
	r.SubjectResource = types.StringValue(m.SubjectResource)
	r.ObjectResourceId = types.StringValue(m.ObjectResourceID)
	r.ObjectResource = types.StringValue(m.ObjectResource)
	r.EnvironmentId = types.StringValue(m.EnvironmentID)
	r.ProjectId = types.StringValue(m.ProjectID)
	r.OrganizationId = types.StringValue(m.OrganizationID)
	r.CreatedAt = types.StringValue(m.CreatedAt.String())
	r.UpdatedAt = types.StringValue(m.UpdatedAt.String())

	return r
}

// descriptionValue returns the description of a relation that the API answered
// with, where prior is the planned or prior description. A description of "" is sent
// and returned as "", so it round-trips, and when prior is "" and the API answers
// with no description, the value stays "" and matches the plan. A description the
// configuration left out stays null.
func descriptionValue(api *string, prior types.String) types.String {
	if api == nil && prior.Equal(types.StringValue("")) {
		return prior
	}
	return types.StringPointerValue(api)
}
