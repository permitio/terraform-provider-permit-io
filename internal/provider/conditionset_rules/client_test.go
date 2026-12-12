package conditionsetrules

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/httpclient"
)

// testClient returns a client that sends the requests it builds itself to the API
// at url.
func testClient(url string) ConditionSetRuleClient {
	return ConditionSetRuleClient{api: apiclient.New(apiclient.Config{
		HTTPClient: httpclient.New("test"), URL: url, Key: mockpermit.APIKey,
		ProjectID: mockpermit.ProjectID, EnvironmentID: mockpermit.EnvironmentID,
	})}
}

// TestConditionSetRuleHTTPRoutes checks that each request the client builds itself
// is the request that the mock's route for it serves.
func TestConditionSetRuleHTTPRoutes(t *testing.T) {
	plan := ConditionSetRuleModel{
		UserSet:     types.StringValue("reviewers"),
		Permission:  types.StringValue("document:read"),
		ResourceSet: types.StringValue("drafts"),
	}

	mockpermit.CheckHTTPRoutes(t, mockpermit.ConditionSetRules,
		map[string]func(ctx context.Context, url string){
			"conditionset_rules.Create (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				rule := plan
				_ = c.Create(ctx, &rule)
			},
			"conditionset_rules.Delete (HTTP)": func(ctx context.Context, url string) {
				c := testClient(url)
				rule := plan
				_ = c.Delete(ctx, &rule)
			},
		})
}

// TestCreateFailsWhenTheAnswerHasNoRule answers the create of a rule with an
// empty list, and checks that Create reports it instead of indexing the list.
func TestCreateFailsWhenTheAnswerHasNoRule(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method+" "+r.URL.Path != "POST /v2/facts/"+mockpermit.ProjectID+"/"+
			mockpermit.EnvironmentID+"/set_rules" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer server.Close()
	client := testClient(server.URL)
	plan := ConditionSetRuleModel{
		UserSet:     types.StringValue("reviewers"),
		Permission:  types.StringValue("document:read"),
		ResourceSet: types.StringValue("drafts"),
	}

	err := client.Create(t.Context(), &plan)

	if err == nil || !strings.Contains(err.Error(), "no condition set rule") {
		t.Errorf("Create = %v, want an error that the answer has no condition set rule", err)
	}
}

func TestGeneratedSetKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{"role or resource key", "editor", "__autogen_editor"},
		{"generated key", "__autogen_editor", "__autogen_editor"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := generatedSetKey(tt.key); got != tt.want {
				t.Errorf("generatedSetKey(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestPermissionFilterValue(t *testing.T) {
	tests := []struct {
		name       string
		permission string
		want       string
	}{
		{"resource action key", "document:read", "read"},
		{"workspace action key", "ws:access", "access"},
		{"bare action key", "read", "read"},
		// Resource-action ids have no colon and must pass through untouched.
		{"resource action id", "a1b2c3d4e5f6", "a1b2c3d4e5f6"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := permissionFilterValue(tt.permission); got != tt.want {
				t.Errorf("permissionFilterValue(%q) = %q, want %q", tt.permission, got, tt.want)
			}
		})
	}
}

func TestRuleID(t *testing.T) {
	tests := []struct {
		name               string
		isRole, isResource types.Bool
		want               string
	}{
		{"no flags", types.BoolValue(false), types.BoolValue(false), "editor,document:read,drafts"},
		{"flags from 1.0", types.BoolNull(), types.BoolNull(), "editor,document:read,drafts"},
		{
			"is_role", types.BoolValue(true), types.BoolValue(false),
			"editor,document:read,drafts,is_role",
		},
		{
			"is_resource", types.BoolValue(false), types.BoolValue(true),
			"editor,document:read,drafts,is_resource",
		},
		{
			"both", types.BoolValue(true), types.BoolValue(true),
			"editor,document:read,drafts,is_role+is_resource",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := ConditionSetRuleModel{
				UserSet:     types.StringValue("editor"),
				Permission:  types.StringValue("document:read"),
				ResourceSet: types.StringValue("drafts"),
				IsRole:      tt.isRole,
				IsResource:  tt.isResource,
			}
			if got := ruleID(model); got != tt.want {
				t.Errorf("ruleID() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestImportStateRejectsMalformedIDs imports with too few or too many parts, an
// empty part, or a fourth part that names no flag or names one in another form,
// and checks that the import fails with the format.
func TestImportStateRejectsMalformedIDs(t *testing.T) {
	r := &ConditionSetRuleResource{}
	var schemaResp resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &schemaResp)
	for _, id := range []string{
		"editor,document:read", "editor,document:read,drafts,is_role,is_resource",
		"editor, ,drafts", "editor,document:read,drafts,role",
		"editor,document:read,drafts,is_resource+is_role",
		"editor,document:read,drafts,IS_ROLE", "editor,document:read,drafts, ",
	} {
		t.Run(id, func(t *testing.T) {
			resp := resource.ImportStateResponse{State: tfsdk.State{
				Schema: schemaResp.Schema,
				Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(t.Context()), nil),
			}}

			r.ImportState(t.Context(), resource.ImportStateRequest{
				ID: id,
			}, &resp)

			const want = "with a fourth part 'is_role', 'is_resource' or 'is_role+is_resource'"
			if !resp.Diagnostics.HasError() ||
				!strings.Contains(resp.Diagnostics.Errors()[0].Detail(), want) {
				t.Errorf("ImportState diagnostics = %v, want an error containing %q",
					resp.Diagnostics, want)
			}
		})
	}
}
