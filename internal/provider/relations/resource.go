package relations

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &RelationResource{}
	_ resource.ResourceWithConfigure   = &RelationResource{}
	_ resource.ResourceWithImportState = &RelationResource{}
)

func NewRelationResource() resource.Resource {
	return &RelationResource{}
}

type RelationResource struct {
	client relationClient
}

func (c *RelationResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_relation"
}

func (c *RelationResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	c.client = relationClient{client: data.Client, api: data.API}
}

func (c *RelationResource) Schema(_ context.Context, _ resource.SchemaRequest, response *resource.SchemaResponse) {
	attributes := common.CreateBaseResourceSchema()

	// The Permit API has no operation that updates a relation, so a new name or
	// description replaces it. The new relation has only the description the
	// configuration gives, so one set outside Terraform is gone.
	for _, name := range []string{"name", "description"} {
		attribute, ok := attributes[name].(schema.StringAttribute)
		if !ok {
			response.Diagnostics.AddError("Invalid relation schema",
				fmt.Sprintf("The base schema's %s is a %T, not a string attribute. "+
					"Please report this issue to the provider developers.",
					name, attributes[name]))
			return
		}
		attribute.PlanModifiers = append(attribute.PlanModifiers,
			stringplanmodifier.RequiresReplace())
		text := strings.TrimSpace(attribute.MarkdownDescription)
		if name == "description" {
			text = "A description of the relation. Leaving it out keeps the one in Permit " +
				"until a change replaces the relation: the new relation has no description."
		}
		attribute.MarkdownDescription = text + " Changing it replaces the relation."
		attributes[name] = attribute
	}

	attributes["subject_resource"] = schema.StringAttribute{
		Required: true,
		MarkdownDescription: "The key of the subject resource: in \"folder is parent of " +
			"file\", the folder resource. " + common.KeyOnlyNote + " Changing it replaces " +
			"the relation.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplace(),
		},
		Validators: []validator.String{common.KeyNotID("permitio_resource")},
	}
	attributes["object_resource"] = schema.StringAttribute{
		Required: true,
		MarkdownDescription: "The key of the object resource, which the relation is " +
			"defined on: in \"folder is parent of file\", the file resource. " +
			common.KeyOnlyNote + " Changing it replaces the relation.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplace(),
		},
		Validators: []validator.String{common.KeyNotID("permitio_resource")},
	}

	attributes["subject_resource_id"] = schema.StringAttribute{
		MarkdownDescription: "The ID of the subject resource.",
		Computed:            true,
	}
	attributes["object_resource_id"] = schema.StringAttribute{
		MarkdownDescription: "The ID of the object resource.",
		Computed:            true,
	}

	response.Schema = schema.Schema{
		Attributes: attributes,
		MarkdownDescription: "Manages a relation between two resources, such as \"folder is " +
			"parent of file\", for relationship-based access control with " +
			"`permitio_role_derivation`. Permit cannot update a relation, so changing any " +
			"argument replaces it. See [the documentation](https://api.permit.io/v2/redoc#" +
			"tag/Resource-Relations/operation/create_resource_relation) for more information " +
			"about Relations",
	}
}

func (c *RelationResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan relationModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)

	if response.Diagnostics.HasError() {
		return
	}

	reality, err := c.client.Create(ctx, plan)

	if err != nil {
		response.Diagnostics.AddError(
			"Failed creating relation",
			common.APIErrorDetail("create", "relation", relationID(plan), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, reality)...)
}

func (c *RelationResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var model relationModel

	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	// An imported relation has only the key of its object resource.
	objectResource := model.ObjectResourceId
	if objectResource.IsNull() {
		objectResource = model.ObjectResource
	}
	reality, err := c.client.Read(ctx, objectResource.ValueString(), model.Key.ValueString(),
		model.Description)

	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(
			"Failed reading relation",
			common.APIErrorDetail("read", "relation", relationID(model), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &reality)...)
}

func (c *RelationResource) Update(_ context.Context, _ resource.UpdateRequest, response *resource.UpdateResponse) {
	common.AddReplaceOnlyUpdateError(&response.Diagnostics, "relation")
}

func (c *RelationResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model relationModel
	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	err := c.client.Delete(ctx, model.ObjectResource.ValueString(), model.Key.ValueString())

	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError(
			"Failed deleting relation",
			common.APIErrorDetail("delete", "relation", relationID(model), err),
		)
		return
	}
}

// relationID names a relation in error messages by its object resource and key.
func relationID(model relationModel) string {
	return model.ObjectResource.ValueString() + "/" + model.Key.ValueString()
}

// ImportState imports a relation by the key of its object resource and its own
// key, the two that name it in the API.
func (c *RelationResource) ImportState(
	ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "object_resource:key", request, response)
}
