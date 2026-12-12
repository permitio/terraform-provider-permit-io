package conditionsetrules

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

// flagPlan plans is_role and is_resource: false when the configuration leaves the
// flag out, and a replacement when the flag changes. A state that a release before
// 1.1.0 wrote has neither flag; while the configuration leaves the flag out too, it
// plans the state's null instead of false, so such a rule plans no change even
// without a refresh, and the next refresh reads the flag as false. The default is
// applied here rather than as the attribute's Default, which would apply to that
// null too and replace the rule.
type flagPlan struct{}

func (flagPlan) Description(context.Context) string {
	return "Defaults to false. Changing the value forces replacement. A state without " +
		"the value plans no change while the configuration leaves it out."
}

func (m flagPlan) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (flagPlan) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest,
	resp *planmodifier.BoolResponse,
) {
	// Nothing to plan on destroy.
	if req.Plan.Raw.IsNull() {
		return
	}
	exists := !req.State.Raw.IsNull()
	if req.ConfigValue.IsNull() {
		if exists && req.StateValue.IsNull() {
			resp.PlanValue = req.StateValue
			return
		}
		resp.PlanValue = types.BoolValue(false)
	}
	if exists {
		resp.RequiresReplace = !resp.PlanValue.Equal(req.StateValue)
	}
}

// keyWhenSet is the validator of a flag that, when true, makes the string
// argument attribute name an object of objectType by its key: it rejects an ID
// there, as common.KeyNotID does. A flag that is not true leaves the argument to
// name a user set or a resource set, which the API takes by key or ID.
type keyWhenSet struct {
	attribute, objectType string
}

func (v keyWhenSet) Description(context.Context) string {
	return fmt.Sprintf("when true, %s must be the key of a %s, not its ID", v.attribute,
		v.objectType)
}

func (v keyWhenSet) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v keyWhenSet) ValidateBool(ctx context.Context, req validator.BoolRequest,
	resp *validator.BoolResponse,
) {
	if !req.ConfigValue.ValueBool() {
		return
	}
	var value types.String
	argument := path.Root(v.attribute)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, argument, &value)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var keyResp validator.StringResponse
	common.KeyNotID(v.objectType).ValidateString(ctx,
		validator.StringRequest{Path: argument, ConfigValue: value}, &keyResp)
	resp.Diagnostics.Append(keyResp.Diagnostics...)
}
