package relationship_tuples

import (
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// tupleModel is the state of a permitio_relationship_tuple.
type tupleModel struct {
	Id       types.String `tfsdk:"id"`
	Subject  types.String `tfsdk:"subject"`
	Relation types.String `tfsdk:"relation"`
	Object   types.String `tfsdk:"object"`
	Tenant   types.String `tfsdk:"tenant"`
}

// TupleRead is a relationship tuple as the API returns it, with the fields the
// resource keeps. It is exported for apicoverage, which decodes the spec's answers
// to the create and the list the provider sends into it.
type TupleRead struct {
	ID       string `json:"id"`
	Subject  string `json:"subject"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
	Tenant   string `json:"tenant"`
}

// tupleCreate is the body of the request that creates a tuple. A tenant left out
// of the configuration, which the plan has as unknown, is left out of it, and the
// API takes the instances' tenant.
type tupleCreate struct {
	Subject  string  `json:"subject"`
	Relation string  `json:"relation"`
	Object   string  `json:"object"`
	Tenant   *string `json:"tenant,omitempty"`
}

// tupleKeys names a tuple the way the API's list filters and delete body do.
type tupleKeys struct {
	Subject  string `json:"subject"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

// keysOf returns the subject, relation and object of model.
func keysOf(model tupleModel) tupleKeys {
	return tupleKeys{
		Subject:  model.Subject.ValueString(),
		Relation: model.Relation.ValueString(),
		Object:   model.Object.ValueString(),
	}
}

// String returns the tuple's import ID,
// subject_resource:subject_instance:relation:object_resource:object_instance,
// which diagnostics name it by.
func (k tupleKeys) String() string {
	return strings.Join([]string{k.Subject, k.Relation, k.Object}, ":")
}

// toModel returns the state of the tuple the API answered with.
func (t TupleRead) toModel() tupleModel {
	return tupleModel{
		Id:       types.StringValue(t.ID),
		Subject:  types.StringValue(t.Subject),
		Relation: types.StringValue(t.Relation),
		Object:   types.StringValue(t.Object),
		Tenant:   types.StringValue(t.Tenant),
	}
}
