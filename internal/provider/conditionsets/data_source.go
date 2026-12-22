package conditionsets

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

var (
	_ datasource.DataSource              = &ConditionSetDataSource{}
	_ datasource.DataSourceWithConfigure = &ConditionSetDataSource{}
)

func NewConditionSetDataSource() datasource.DataSource {
	return &ConditionSetDataSource{}
}

type ConditionSetDataSource struct {
	client ConditionSetClient
}

// conditionSetDataSourceModel is a user set or a resource set that the
// permitio_condition_set data source looks up by key.
type conditionSetDataSourceModel struct {
	Id             types.String         `tfsdk:"id"`
	OrganizationId types.String         `tfsdk:"organization_id"`
	ProjectId      types.String         `tfsdk:"project_id"`
	EnvironmentId  types.String         `tfsdk:"environment_id"`
	Key            types.String         `tfsdk:"key"`
	Name           types.String         `tfsdk:"name"`
	Description    types.String         `tfsdk:"description"`
	Type           types.String         `tfsdk:"type"`
	Resource       types.String         `tfsdk:"resource"`
	Conditions     jsontypes.Normalized `tfsdk:"conditions"`
	ParentId       types.String         `tfsdk:"parent_id"`
	RenderIssue    types.Object         `tfsdk:"render_issue"`
}

func (d *ConditionSetDataSource) Configure(ctx context.Context, request datasource.ConfigureRequest, response *datasource.ConfigureResponse) {
	data := providerdata.ConfigureDataSource(ctx, request, response)
	if data == nil {
		return
	}
	d.client = ConditionSetClient{client: data.Client, api: data.API}
}

func (d *ConditionSetDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_condition_set"
}

// Schema defines the schema for the data source. Only key selects the condition
// set. The other settable attributes are accepted so that older configurations
// keep working, and hold the values read from Permit.
func (d *ConditionSetDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a user set or a resource set by its key, such as one " +
			"that Terraform does not manage, for use in a `permitio_condition_set_rule`. " +
			"Only `key` selects the set; every other attribute holds what Permit returns.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID Permit assigns to the condition set.",
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the organization the condition set belongs to.",
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the project the condition set belongs to.",
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the environment the condition set belongs to.",
			},
			"key": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The key of the user set or resource set to read.",
			},
			"name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name of the condition set. " +
					common.LookupOnlyInputNote,
			},
			"description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The description of the condition set, or null when it " +
					"has none. " + common.LookupOnlyInputNote,
			},
			"type": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "`userset` for a user set or `resourceset` for a resource " +
					"set. " + common.LookupOnlyInputNote,
			},
			"resource": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The key of the resource a resource set selects " +
					"instances of, or null for a user set. " + common.LookupOnlyInputNote,
			},
			"conditions": schema.StringAttribute{
				Optional:   true,
				Computed:   true,
				CustomType: jsontypes.NormalizedType{},
				MarkdownDescription: "The conditions of the set, as a JSON object; read them " +
					"with `jsondecode`. " + common.LookupOnlyInputNote,
			},
			"parent_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the parent condition set, if any.",
			},
			"render_issue": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: renderIssueDescription(),
				Attributes: map[string]schema.Attribute{
					"code": schema.StringAttribute{
						Computed:            true,
						MarkdownDescription: renderIssueCodeDescription(),
					},
					"message": schema.StringAttribute{
						Computed:            true,
						MarkdownDescription: renderIssueMessageDescription,
					},
					"since": schema.StringAttribute{
						Computed:            true,
						MarkdownDescription: renderIssueSinceDescription,
					},
				},
			},
		},
	}
}

// Read refreshes the Terraform state with the latest data.
func (d *ConditionSetDataSource) Read(ctx context.Context, request datasource.ReadRequest, response *datasource.ReadResponse) {
	var config conditionSetDataSourceModel

	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	key := config.Key.ValueString()
	conditionSet, err := d.client.get(ctx, key)
	if err != nil {
		response.Diagnostics.AddError(
			"Unable to read condition set",
			common.APIErrorDetail("read", "condition set", key, err),
		)
		return
	}

	state, err := newConditionSetDataSourceModel(conditionSet)
	if err != nil {
		response.Diagnostics.AddError(
			"Unable to read condition set",
			common.APIErrorDetail("read", "condition set", key, err),
		)
		return
	}

	response.Diagnostics.Append(renderIssueWarning(typeOf(conditionSet), state.Key,
		state.RenderIssue)...)
	response.Diagnostics.Append(response.State.Set(ctx, &state)...)
}

func newConditionSetDataSourceModel(
	conditionSet *ConditionSetRead,
) (conditionSetDataSourceModel, error) {
	conditions, err := common.JSONObjectValue(conditionSet.Conditions,
		jsontypes.NewNormalizedNull())
	if err != nil {
		return conditionSetDataSourceModel{}, fmt.Errorf("encoding the conditions: %w", err)
	}

	resource := types.StringNull()
	if conditionSet.Resource != nil {
		resource = types.StringValue(conditionSet.Resource.Key)
	}

	return conditionSetDataSourceModel{
		Id:             types.StringValue(conditionSet.ID),
		OrganizationId: types.StringValue(conditionSet.OrganizationID),
		ProjectId:      types.StringValue(conditionSet.ProjectID),
		EnvironmentId:  types.StringValue(conditionSet.EnvironmentID),
		Key:            types.StringValue(conditionSet.Key),
		Name:           types.StringValue(conditionSet.Name),
		Description:    types.StringPointerValue(conditionSet.Description),
		Type:           types.StringValue(string(typeOf(conditionSet))),
		Resource:       resource,
		Conditions:     conditions,
		ParentId:       types.StringPointerValue(conditionSet.ParentID),
		RenderIssue:    renderIssueValue(conditionSet.RenderIssue),
	}, nil
}
