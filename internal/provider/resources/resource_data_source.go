package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

var (
	_ datasource.DataSource              = &ResourceDataSource{}
	_ datasource.DataSourceWithConfigure = &ResourceDataSource{}
)

func NewResourceDataSource() datasource.DataSource {
	return &ResourceDataSource{}
}

type ResourceDataSource struct {
	ResourceClient
}
type actionsModel struct {
	Id          types.String         `tfsdk:"id"`
	Name        types.String         `tfsdk:"name"`
	Description types.String         `tfsdk:"description"`
	Attributes  jsontypes.Normalized `tfsdk:"attributes"`
}

type attributeModel struct {
	Type        types.String `tfsdk:"type"`
	Description types.String `tfsdk:"description"`
}

type attributesModel map[string]attributeModel

// newAttributesModelsWithPlan converts the attributes the API returned to the
// Terraform model. It returns null when the API returned none or an empty object
// and planAttributes is null, the user did not set attributes, to avoid a "was
// null, but now empty map" inconsistency.
func newAttributesModelsWithPlan(
	read map[string]AttributeBlockRead, planAttributes attributesModel,
) attributesModel {
	if read == nil || (len(read) == 0 && planAttributes == nil) {
		return nil
	}
	attributes := make(attributesModel, len(read))
	for key, attribute := range read {
		attributes[key] = attributeModel{
			Type:        types.StringValue(attribute.Type),
			Description: types.StringPointerValue(attribute.Description),
		}
	}
	return attributes
}

func (a attributesModel) toBlocks() map[string]attributeBlockCreate {
	var attributes map[string]attributeBlockCreate
	if a == nil {
		return attributes
	}
	attributes = make(map[string]attributeBlockCreate)
	for key, attribute := range a {
		attributes[key] = attributeBlockCreate{
			Type:        attribute.Type.ValueString(),
			Description: attribute.Description.ValueStringPointer(),
		}
	}
	return attributes
}

type ResourceModel struct {
	Id             types.String            `tfsdk:"id"`
	OrganizationId types.String            `tfsdk:"organization_id"`
	ProjectId      types.String            `tfsdk:"project_id"`
	EnvironmentId  types.String            `tfsdk:"environment_id"`
	CreatedAt      types.String            `tfsdk:"created_at"`
	UpdatedAt      types.String            `tfsdk:"updated_at"`
	Key            types.String            `tfsdk:"key"`
	Name           types.String            `tfsdk:"name"`
	Urn            types.String            `tfsdk:"urn"`
	Description    types.String            `tfsdk:"description"`
	Actions        map[string]actionsModel `tfsdk:"actions"`
	Attributes     attributesModel         `tfsdk:"attributes"`
	TypeAttributes jsontypes.Normalized    `tfsdk:"type_attributes"`
}

func (d *ResourceDataSource) Configure(ctx context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	data := providerdata.ConfigureDataSource(ctx, request, response)
	if data == nil {
		return
	}
	d.client = data.Client
	d.api = data.API
}

func (d *ResourceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_resource"
}

// Schema defines the schema for the data source.
func (d *ResourceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a resource by its key, with its actions and attributes, " +
			"such as one that Terraform does not manage. Only `key` selects the resource; " +
			"every other attribute holds what Permit returns.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID Permit assigns to the resource.",
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the organization the resource belongs to.",
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the project the resource belongs to.",
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the environment the resource belongs to.",
			},
			"created_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "When the resource was created.",
			},
			"updated_at": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "When the resource was last updated.",
			},
			"key": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The key of the resource to read.",
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The name of the resource. " + common.LookupOnlyInputNote,
			},
			"urn": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The URN of the resource, or null when it has none. " +
					common.LookupOnlyInputNote,
			},
			"description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The description of the resource, or null when it has " +
					"none. " + common.LookupOnlyInputNote,
			},
			"actions": schema.MapNestedAttribute{
				MarkdownDescription: "The actions of the resource, by action key. " +
					common.LookupOnlyInputNote,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The ID Permit assigns to the action.",
						},
						"name": schema.StringAttribute{
							Optional:            true,
							Computed:            true,
							MarkdownDescription: "The name of the action.",
						},
						"description": schema.StringAttribute{
							Optional:            true,
							Computed:            true,
							MarkdownDescription: "The description of the action, or null.",
						},
						"attributes": schema.StringAttribute{
							Optional:   true,
							Computed:   true,
							CustomType: jsontypes.NormalizedType{},
							MarkdownDescription: "The attributes of the action as a JSON " +
								"object, or null when it has none.",
						},
					},
				},
				Optional: true,
				Computed: true,
			},
			"attributes": schema.MapNestedAttribute{
				MarkdownDescription: "The attributes of the resource, by attribute key. " +
					common.LookupOnlyInputNote,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"type": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: common.AttributeTypeDescription,
							Validators: []validator.String{
								common.AttributeTypeValidator{},
							},
						},
						"description": schema.StringAttribute{
							Optional:            true,
							Computed:            true,
							MarkdownDescription: "The description of the attribute, or null.",
						},
					},
				},
				Optional: true,
				Computed: true,
			},
			"type_attributes": schema.StringAttribute{
				Optional:   true,
				Computed:   true,
				CustomType: jsontypes.NormalizedType{},
				MarkdownDescription: "The key and value pairs of the resource type itself " +
					"as a JSON object, or null when it has none. " +
					common.LookupOnlyInputNote,
			},
		},
	}
}

// Read refreshes the Terraform state with the latest data.
func (d *ResourceDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var data ResourceModel

	response.Diagnostics.Append(request.Config.Get(ctx, &data)...)
	if response.Diagnostics.HasError() {
		return
	}

	state, err := d.ResourceRead(ctx, data)
	if err != nil {
		response.Diagnostics.AddError(
			"Unable to Read Resource",
			common.APIErrorDetail("read", "resource", data.Key.ValueString(), err),
		)
		return
	}

	// Set state
	diags := response.State.Set(ctx, &state)
	response.Diagnostics.Append(diags...)
	if response.Diagnostics.HasError() {
		return
	}
}
