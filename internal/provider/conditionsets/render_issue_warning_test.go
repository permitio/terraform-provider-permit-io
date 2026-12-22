package conditionsets

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// TestRenderIssueWarning creates a user set in the mock Permit API and calls each
// method that puts it in the state or in a data source, before and after Permit finds
// an issue with it. With an issue, each gives exactly one warning, which names the set,
// says what is wrong and which version it is about, and no error; without one, no
// diagnostic. Create is checked only without an issue, since Permit finds one after the
// create. terraform-plugin-testing cannot check a warning, so this calls the methods
// itself.
func TestRenderIssueWarning(t *testing.T) {
	m := mockpermit.New(t, mockpermit.ConditionSets)
	ctx := t.Context()
	client := testClient(m.URL)
	set := &conditionSetResource{client: client, conditionSetType: models.ConditionSetTypeUserSet}

	var schema resource.SchemaResponse
	(&UserSetResource{*set}).Schema(ctx, resource.SchemaRequest{}, &schema)
	model := userSetModel{
		Id: types.StringUnknown(), OrganizationId: types.StringUnknown(),
		ProjectId: types.StringUnknown(), EnvironmentId: types.StringUnknown(),
		Key: types.StringValue("engineers"), Name: types.StringValue("Engineers"),
		Conditions:  jsontypes.NewNormalizedValue(`{"allOf":[]}`),
		RenderIssue: types.ObjectUnknown(renderIssueTypes),
	}
	plan := tfsdk.Plan{Schema: schema.Schema}
	noDiagnostics(t, "building the plan", plan.Set(ctx, model))
	created := resource.CreateResponse{State: tfsdk.State{Schema: schema.Schema}}
	set.Create(ctx, resource.CreateRequest{Plan: plan}, &created)
	noDiagnostics(t, "Create", created.Diagnostics)

	calls := map[string]func() diag.Diagnostics{
		"resource Read": func() diag.Diagnostics {
			resp := resource.ReadResponse{State: created.State}
			set.Read(ctx, resource.ReadRequest{State: created.State}, &resp)
			return resp.Diagnostics
		},
		"resource Update": func() diag.Diagnostics {
			resp := resource.UpdateResponse{State: created.State}
			set.Update(ctx, resource.UpdateRequest{Plan: plan, State: created.State}, &resp)
			return resp.Diagnostics
		},
		"data source Read": func() diag.Diagnostics {
			return readDataSource(ctx, t, client, "engineers")
		},
	}
	for name, call := range calls {
		noDiagnostics(t, name+" without an issue", call())
	}

	m.SetStored("condition_sets/engineers", map[string]any{"render_issue": map[string]any{
		"code": "opa_check", "message": "undefined function", "since": "2026-12-20T10:00:00Z",
	}})
	for name, call := range calls {
		diags := call()
		if diags.HasError() || len(diags) != 1 {
			t.Errorf("%s of a set with an issue gave %v, want one warning", name, diags)
			continue
		}
		if got, want := diags[0].Summary(),
			`Permit cannot apply the user set "engineers"`; got != want {
			t.Errorf("%s: summary = %q, want %q", name, got, want)
		}
		for _, want := range []string{
			"opa_check", "undefined function", "2026-12-20T10:00:00Z",
			"the version Permit had when Terraform read the set",
		} {
			if !strings.Contains(diags[0].Detail(), want) {
				t.Errorf("%s: detail = %q, want it to contain %q", name, diags[0].Detail(), want)
			}
		}
	}
}

// TestRenderIssueWarningNamesSet checks how the warning names each type of set, and a
// type the API adds later.
func TestRenderIssueWarningNamesSet(t *testing.T) {
	issue := renderIssueValue(&renderIssueRead{Code: "too_large", Message: "m", Since: "s"})
	for setType, want := range map[models.ConditionSetType]string{
		models.ConditionSetTypeUserSet:     `Permit cannot apply the user set "x"`,
		models.ConditionSetTypeResourceSet: `Permit cannot apply the resource set "x"`,
		"later":                            `Permit cannot apply the condition set "x"`,
	} {
		diags := renderIssueWarning(setType, types.StringValue("x"), issue)
		if len(diags) != 1 || diags[0].Summary() != want {
			t.Errorf("renderIssueWarning of a %s gave %v, want the summary %q", setType, diags,
				want)
		}
	}
}

// readDataSource reads the condition set with the key through the data source and
// returns the diagnostics.
func readDataSource(ctx context.Context, t *testing.T, client ConditionSetClient, key string,
) diag.Diagnostics {
	t.Helper()
	source := &ConditionSetDataSource{client: client}
	var schema datasource.SchemaResponse
	source.Schema(ctx, datasource.SchemaRequest{}, &schema)
	state := tfsdk.State{Schema: schema.Schema}
	noDiagnostics(t, "building the config", state.Set(ctx, conditionSetDataSourceModel{
		Key: types.StringValue(key), RenderIssue: types.ObjectNull(renderIssueTypes),
	}))
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schema.Schema}}
	source.Read(ctx, datasource.ReadRequest{
		Config: tfsdk.Config{Schema: schema.Schema, Raw: state.Raw},
	}, &resp)
	return resp.Diagnostics
}

func noDiagnostics(t *testing.T, step string, diags diag.Diagnostics) {
	t.Helper()
	if len(diags) != 0 {
		t.Fatalf("%s gave %v, want no diagnostics", step, diags)
	}
}
