// Package relationship_tuples implements permitio_relationship_tuple, a relation
// between two resource instances, such as a folder that is the parent of a
// document.
package relationship_tuples

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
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
	_ resource.Resource                = &TupleResource{}
	_ resource.ResourceWithConfigure   = &TupleResource{}
	_ resource.ResourceWithImportState = &TupleResource{}
)

// objectType names a relationship tuple in diagnostics.
const objectType = "relationship tuple"

// importFormat is the format of the import ID, whose parts make the subject, the
// relation and the object.
const importFormat = "subject_resource:subject_instance:relation:object_resource:object_instance"

func NewTupleResource() resource.Resource {
	return &TupleResource{}
}

// TupleResource is permitio_relationship_tuple.
type TupleResource struct {
	client tupleClient
}

func (r *TupleResource) Configure(ctx context.Context, request resource.ConfigureRequest,
	response *resource.ConfigureResponse,
) {
	data := providerdata.Configure(ctx, request, response)
	if data == nil {
		return
	}
	r.client = tupleClient{api: data.API}
}

func (r *TupleResource) Metadata(_ context.Context, request resource.MetadataRequest,
	response *resource.MetadataResponse,
) {
	response.TypeName = request.ProviderTypeName + "_relationship_tuple"
}

func (r *TupleResource) Schema(_ context.Context, _ resource.SchemaRequest,
	response *resource.SchemaResponse,
) {
	// instance returns the schema of the subject or the object, described with an
	// example instance and the names of the permitio_resource and the
	// permitio_resource_instance that hold it.
	instance := func(role, example, resourceName, instanceName string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: fmt.Sprintf("The %s instance, written "+
				"`resource_key:instance_key`, such as `%s`. Set the instance key from the "+
				"`key` of a `permitio_resource_instance`, such as "+
				"`\"${permitio_resource.%s.key}:${permitio_resource_instance.%s.key}\"`, "+
				"so that Terraform creates the instance first. %s Changing it replaces the "+
				"tuple.", role, example, resourceName, instanceName, common.UseKeyNote),
			Required: true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
			Validators: []validator.String{instanceReference{}},
		}
	}
	response.Schema = schema.Schema{
		MarkdownDescription: "Manages a relationship tuple: a relation between two " +
			"resource instances, such as a folder that is the `parent` of a document. A " +
			"`permitio_role_derivation` linked by the relation then gives the users who " +
			"have a role on the subject instance a role on the object instance. " +
			"Both instances must be in the same tenant. Permit creates an instance that " +
			"the tuple names and that does not exist, which Terraform would not manage " +
			"or destroy, so create the instances with `permitio_resource_instance` and " +
			"refer to them. Every argument forces replacement: changing one deletes the " +
			"tuple and creates a new one. See [the documentation](https://api.permit.io/v2/" +
			"redoc#tag/Relationship-tuples) for more information.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The ID Permit assigns to the tuple.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"subject": instance("subject", "folder:reports", "folder", "reports"),
			"relation": schema.StringAttribute{
				MarkdownDescription: "The key of the relation, such as `parent`: a " +
					"`permitio_relation` whose `object_resource` is the object's resource " +
					"and whose `subject_resource` is the subject's resource. " +
					common.KeyOnlyNote + " Changing it replaces the tuple.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{common.KeyNotID("permitio_relation")},
			},
			"object": instance("object", "document:q3-summary", "document", "summary"),
			"tenant": schema.StringAttribute{
				MarkdownDescription: "The key of the tenant of the two instances. Leave it " +
					"out to take the instances' tenant. Permit ignores it when the instances " +
					"exist, so a tenant that is not their tenant's key, such as another " +
					"tenant or a tenant ID, fails the apply, and the provider deletes the " +
					"tuple Permit created. Changing it replaces the tuple.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
		},
	}
}

// Create creates the tuple, unless Permit already holds it: the API answers the
// create of a tuple that exists with that tuple, so this resource would take over
// a tuple it did not create, and its destroy would delete it. The API reference
// documents no 404 for the list; a 404 is taken as no tuple, and the create then
// reports anything that is missing.
func (r *TupleResource) Create(ctx context.Context, request resource.CreateRequest,
	response *resource.CreateResponse,
) {
	var plan tupleModel
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	if response.Diagnostics.HasError() {
		return
	}

	keys := keysOf(plan)
	existing, found, err := r.client.find(ctx, keys)
	if err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to create "+objectType,
			common.APIErrorDetail("create", objectType, keys.String(), err))
		return
	}
	if found {
		response.Diagnostics.AddError("Relationship tuple already exists",
			fmt.Sprintf("Permit already holds the relationship tuple %q in tenant %q, and "+
				"this resource does not take over a tuple it did not create. Import it "+
				"to manage it here:\n\n  terraform import permitio_relationship_tuple.<name> "+
				"%q\n\nor delete it in Permit and apply again.", keys.String(),
				existing.Tenant.ValueString(), keys.String()))
		return
	}

	created, err := r.client.create(ctx, plan)
	if err != nil {
		response.Diagnostics.AddError("Unable to create "+objectType,
			common.APIErrorDetail("create", objectType, keys.String(), err))
		return
	}
	if !plan.Tenant.IsUnknown() && !created.Tenant.Equal(plan.Tenant) {
		r.undoCreateInOtherTenant(ctx, plan, created, response)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, created)...)
}

// undoCreateInOtherTenant deletes a tuple that the API created in another tenant
// than the configured one, and reports the two tenants. The API ignores the tenant
// of a create whose instances exist and takes theirs, so a tenant that is not the
// instances' tenant key would otherwise leave a state that does not match the
// plan. Create found no such tuple before it sent the create, so the tuple is this
// apply's own. When the delete fails, the tuple is kept in the state, which the
// error taints, so that the next apply or destroy deletes it.
func (r *TupleResource) undoCreateInOtherTenant(ctx context.Context, plan, created tupleModel,
	response *resource.CreateResponse,
) {
	keys := keysOf(plan)
	detail := fmt.Sprintf("The relationship tuple %q names instances of tenant %q, and "+
		"Permit created it there: it ignores the tenant of a tuple whose instances exist. "+
		"The configuration has tenant %q. Set tenant to the key of the instances' tenant, "+
		"not its ID, or leave it out to take the instances' tenant.", keys.String(),
		created.Tenant.ValueString(), plan.Tenant.ValueString())
	if err := r.client.delete(ctx, keys); err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Relationship tuple created in another tenant",
			detail+"\n\nDeleting the tuple again failed, so it stays in the state and "+
				"the next apply or destroy deletes it: "+
				common.APIErrorDetail("delete", objectType, keys.String(), err))
		response.Diagnostics.Append(response.State.Set(ctx, created)...)
		return
	}
	response.Diagnostics.AddError("Relationship tuple created in another tenant",
		detail+" The tuple was deleted again.")
}

func (r *TupleResource) Read(ctx context.Context, request resource.ReadRequest,
	response *resource.ReadResponse,
) {
	var state tupleModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	keys := keysOf(state)
	read, found, err := r.client.find(ctx, keys)
	if err != nil {
		if common.IsNotFoundErr(err) {
			response.State.RemoveResource(ctx)
			return
		}
		response.Diagnostics.AddError("Unable to read "+objectType,
			common.APIErrorDetail("read", objectType, keys.String(), err))
		return
	}
	if !found {
		response.State.RemoveResource(ctx)
		return
	}

	response.Diagnostics.Append(response.State.Set(ctx, read)...)
}

func (r *TupleResource) Update(_ context.Context, _ resource.UpdateRequest,
	response *resource.UpdateResponse,
) {
	common.AddReplaceOnlyUpdateError(&response.Diagnostics, objectType)
}

// Delete deletes the tuple. The API reference documents no 404 for the delete; a
// 404 is taken as a tuple that is gone.
func (r *TupleResource) Delete(ctx context.Context, request resource.DeleteRequest,
	response *resource.DeleteResponse,
) {
	var state tupleModel
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	keys := keysOf(state)
	if err := r.client.delete(ctx, keys); err != nil && !common.IsNotFoundErr(err) {
		response.Diagnostics.AddError("Unable to delete "+objectType,
			common.APIErrorDetail("delete", objectType, keys.String(), err))
		return
	}
}

// ImportState imports a tuple by its subject, relation and object, as
// subject_resource:subject_instance:relation:object_resource:object_instance.
func (r *TupleResource) ImportState(ctx context.Context,
	request resource.ImportStateRequest, response *resource.ImportStateResponse,
) {
	parts, ok := common.ImportIDParts(importFormat, request.ID, &response.Diagnostics)
	if !ok {
		return
	}
	for name, value := range map[string]string{
		"subject":  parts[0] + ":" + parts[1],
		"relation": parts[2],
		"object":   parts[3] + ":" + parts[4],
	} {
		response.Diagnostics.Append(
			response.State.SetAttribute(ctx, path.Root(name), value)...)
	}
}
