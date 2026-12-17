package tenants

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                = &TenantResource{}
	_ resource.ResourceWithConfigure   = &TenantResource{}
	_ resource.ResourceWithImportState = &TenantResource{}
)

func NewTenantResource() resource.Resource {
	return &TenantResource{}
}

type TenantResource struct {
	client tenantClient
}

func (r *TenantResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = tenantClient{client: data.Client, api: data.API}
}

func (r *TenantResource) Metadata(_ context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_tenant"
}

func (r *TenantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := common.CreateBaseResourceSchema()

	attributes["description"] = schema.StringAttribute{
		MarkdownDescription: "A description of the tenant. Leaving it out keeps the one in " +
			"Permit; set it to `\"\"` to clear it.",
		Optional: true,
		Computed: true,
	}

	attributes["last_action_at"] = schema.StringAttribute{
		MarkdownDescription: "Date and time when the tenant was last active (ISO_8601 format). In other words, this is the last time a permission check was done on a resource belonging to this tenant.",
		Computed:            true,
	}

	attributes["attributes"] = schema.StringAttribute{
		MarkdownDescription: "Arbitrary tenant attributes in JSON format that will be used to enforce attribute-based access control policies. A JSON object, such as `jsonencode({ tier = \"gold\" })`. Differences in whitespace and key order from the object Permit returns do not show as changes. Leaving the argument out means the tenant has no attributes, so removing it clears them in Permit.",
		Optional:            true,
		CustomType:          jsontypes.NormalizedType{},
		Validators: []validator.String{common.JSONObject("Invalid tenant attributes",
			"attributes must be a JSON object, such as jsonencode({ tier = \"gold\" }) "+
				"returns, not %s. Leave the argument out for a tenant without attributes.")},
	}

	resp.Schema = schema.Schema{
		Attributes:          attributes,
		MarkdownDescription: "Manages a Permit.io tenant. Tenants represent isolated groups or organizations within your application. See [the documentation](https://api.permit.io/v2/redoc#tag/Tenants) for more information about tenants.",
	}
}

func (r *TenantResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var plan tenantModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)

	if response.Diagnostics.HasError() {
		return
	}

	tenantRead, err := r.client.Create(ctx, plan)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to create tenant",
			common.APIErrorDetail("create", "tenant", plan.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, tenantRead)...)
}

func (r *TenantResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var model tenantModel

	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	tenantRead, err := r.client.Read(ctx, model)

	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError(
			"Unable to read tenant",
			common.APIErrorDetail("read", "tenant", model.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, &tenantRead)...)
}

func (r *TenantResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var plan tenantModel

	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)

	if response.Diagnostics.HasError() {
		return
	}

	tenantRead, err := r.client.Update(ctx, plan)

	if err != nil {
		response.Diagnostics.AddError(
			"Unable to update tenant",
			common.APIErrorDetail("update", "tenant", plan.Key.ValueString(), err),
		)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, tenantRead)...)
}

func (r *TenantResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model tenantModel
	response.Diagnostics.Append(request.State.Get(ctx, &model)...)

	if response.Diagnostics.HasError() {
		return
	}

	err := r.client.Delete(ctx, model.Key.ValueString())

	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError(
			"Unable to delete tenant",
			common.APIErrorDetail("delete", "tenant", model.Key.ValueString(), err),
		)
	}
}

// ImportState imports a tenant by its key.
func (r *TenantResource) ImportState(
	ctx context.Context, request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	common.ImportState(ctx, "key", request, response)
}
