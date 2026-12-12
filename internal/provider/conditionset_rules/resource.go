package conditionsetrules

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/providerdata"
)

// Ensure the implementation satisfies the expected interfaces.
var (
	_ resource.Resource                 = &ConditionSetRuleResource{}
	_ resource.ResourceWithConfigure    = &ConditionSetRuleResource{}
	_ resource.ResourceWithImportState  = &ConditionSetRuleResource{}
	_ resource.ResourceWithUpgradeState = &ConditionSetRuleResource{}
)

func NewConditionSetRuleResource() resource.Resource {
	return &ConditionSetRuleResource{}
}

type ConditionSetRuleResource struct {
	client ConditionSetRuleClient
}

func (c *ConditionSetRuleResource) Configure(ctx context.Context,
	request resource.ConfigureRequest, response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	c.client = ConditionSetRuleClient{client: data.Client, api: data.API}
}

func (c *ConditionSetRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	// should be completely implemented in ResourceSet/UserSet
	resp.TypeName = req.ProviderTypeName + "_condition_set_rule"
}

func (c *ConditionSetRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// Version 1 has is_role and is_resource; see UpgradeState.
		Version: 1,
		MarkdownDescription: "Grants a permission to the users in a user set, or to the " +
			"users who have a top-level role, on the resources in a resource set, or on " +
			"every instance of a resource. Every argument forces replacement: changing one " +
			"removes the rule and creates a new one. See [our documentation]" +
			"(https://api.permit.io/v2/redoc#tag/Condition-Set-Rules) for more information on " +
			"condition set rules.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the condition set rule",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"organization_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the organization that owns the condition set rule",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"project_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the project that owns the condition set rule",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"environment_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Unique id of the environment that owns the condition set rule",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"user_set": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the user set that will be given permission, " +
					"i.e: all the users matching this rule will be given the specified " +
					"permission. With `is_role`, the key of a top-level role instead.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"permission": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The permission that will be granted to the userset on the resourceset. The permission can be either a resource action id, or {resource_key}:{action_key}, i.e: the \"permission name\".",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"resource_set": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The key of the resource set that represents the " +
					"resources that are granted for access, i.e: all the resources matching " +
					"this rule can be accessed by the user set to perform the granted " +
					"permission. With `is_resource`, the key of a resource instead.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"is_role": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether `user_set` is the key of a top-level role " +
					"instead of a user set. When `true`, the rule grants the permission to " +
					"every user who has the role, through the user set that Permit generates " +
					"for the role, whose key is the role's key after `__autogen_`. Defaults " +
					"to `false`.",
				Validators:    []validator.Bool{keyWhenSet{"user_set", "permitio_role"}},
				PlanModifiers: []planmodifier.Bool{flagPlan{}},
			},
			"is_resource": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether `resource_set` is the key of a resource " +
					"instead of a resource set. When `true`, the rule grants the permission " +
					"on every instance of the resource, through the resource set that Permit " +
					"generates for the resource, whose key is the resource's key after " +
					"`__autogen_`. Defaults to `false`.",
				Validators:    []validator.Bool{keyWhenSet{"resource_set", "permitio_resource"}},
				PlanModifiers: []planmodifier.Bool{flagPlan{}},
			},
		},
	}
}

func (c *ConditionSetRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var (
		plan ConditionSetRuleModel
	)

	diags := req.Plan.Get(ctx, &plan)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	if err := c.client.Create(ctx, &plan); err != nil {
		resp.Diagnostics.AddError(
			"Unable to create condition set rule",
			common.APIErrorDetail("create", "condition set rule", ruleID(plan), err),
		)
		return
	}

	// Set state to fully populated data
	diags = resp.State.Set(ctx, plan)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}
}

func (c *ConditionSetRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ConditionSetRuleModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	state, err := c.client.Read(ctx, data)

	if err != nil {
		// If the rule no longer exists in Permit, drop it from state so it is recreated.
		if common.IsNotFoundErr(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError(
			"Unable to Read Condition Set Rule",
			common.APIErrorDetail("read", "condition set rule", ruleID(data), err),
		)
		return
	}

	// Set state
	diags := resp.State.Set(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
}

// Update reports an error: every attribute of a rule forces replacement, so
// Terraform never calls it.
func (c *ConditionSetRuleResource) Update(
	_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	common.AddReplaceOnlyUpdateError(&resp.Diagnostics, "condition set rule")
}

// Delete deletes the resource and removes the Terraform state on success.
func (c *ConditionSetRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	// Retrieve values from state
	var state ConditionSetRuleModel
	diags := req.State.Get(ctx, &state)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	err := c.client.Delete(ctx, &state)

	if err != nil && !common.IsNotFoundErr(err) {
		resp.Diagnostics.AddError(
			"Error Deleting Condition Set Rule",
			common.APIErrorDetail("delete", "condition set rule", ruleID(state), err),
		)
		return
	}
}

// ruleID names a condition set rule in error messages the way its import ID does,
// as user_set,permission,resource_set, with the flags after a fourth comma when it
// has any.
func ruleID(model ConditionSetRuleModel) string {
	parts := []string{
		model.UserSet.ValueString(),
		model.Permission.ValueString(),
		model.ResourceSet.ValueString(),
	}
	var flags []string
	if model.IsRole.ValueBool() {
		flags = append(flags, "is_role")
	}
	if model.IsResource.ValueBool() {
		flags = append(flags, "is_resource")
	}
	if len(flags) > 0 {
		parts = append(parts, strings.Join(flags, "+"))
	}
	return strings.Join(parts, ",")
}

// importFlags maps each fourth part an import ID can have to the is_role and
// is_resource it sets.
var importFlags = map[string][2]bool{
	"is_role":             {true, false},
	"is_resource":         {false, true},
	"is_role+is_resource": {true, true},
}

// addImportError adds the error of a malformed import ID: what is wrong with it,
// then the format and examples of an import ID.
func addImportError(diags *diag.Diagnostics, problem string) {
	diags.AddError("Invalid Import ID Format", problem+"\n\n"+
		"Expected import ID format: 'user_set,permission,resource_set', with a fourth "+
		"part 'is_role', 'is_resource' or 'is_role+is_resource' for a rule that sets "+
		"those flags.\n\n"+
		"Example: terraform import permitio_condition_set_rule.example "+
		"\"admins,document:read,sensitive-docs\"\n"+
		"Example: terraform import permitio_condition_set_rule.example "+
		"\"editor,document:read,document,is_role+is_resource\"")
}

// UpgradeState upgrades a state of schema version 0, which a release before 1.1.0
// wrote without is_role and is_resource, to version 1. Such a rule names a user set
// and a resource set, so both flags are false. Were they left null until a refresh
// read them, a refresh-only plan would report the rule as changed outside Terraform.
func (c *ConditionSetRuleResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	var current resource.SchemaResponse
	c.Schema(ctx, resource.SchemaRequest{}, &current)
	// Version 0 is version 1 without the flags, which decode as null.
	prior := current.Schema
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &prior,
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest,
				resp *resource.UpgradeStateResponse,
			) {
				var data ConditionSetRuleModel
				resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
				if resp.Diagnostics.HasError() {
					return
				}
				data.IsRole = types.BoolValue(data.IsRole.ValueBool())
				data.IsResource = types.BoolValue(data.IsResource.ValueBool())
				resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
			},
		},
	}
}

// ImportState implements resource.ResourceWithImportState.
func (c *ConditionSetRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	idParts := strings.Split(req.ID, ",")

	if len(idParts) != 3 && len(idParts) != 4 {
		addImportError(&resp.Diagnostics,
			fmt.Sprintf("Got %d parts, expected 3 or 4.", len(idParts)))
		return
	}

	userSet := strings.TrimSpace(idParts[0])
	permission := strings.TrimSpace(idParts[1])
	resourceSet := strings.TrimSpace(idParts[2])

	if userSet == "" || permission == "" || resourceSet == "" {
		addImportError(&resp.Diagnostics, fmt.Sprintf("Import ID contains empty values. "+
			"All three parts must be non-empty. Got: user_set='%s', permission='%s', "+
			"resource_set='%s'.", userSet, permission, resourceSet))
		return
	}

	var flags [2]bool
	if len(idParts) == 4 {
		var ok bool
		flags, ok = importFlags[strings.TrimSpace(idParts[3])]
		if !ok {
			addImportError(&resp.Diagnostics, fmt.Sprintf("The fourth part is %q.", idParts[3]))
			return
		}
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_set"), userSet)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("permission"), permission)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("resource_set"), resourceSet)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("is_role"), flags[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("is_resource"), flags[1])...)
}
