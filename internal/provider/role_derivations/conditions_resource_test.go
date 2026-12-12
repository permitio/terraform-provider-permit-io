package role_derivations_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const (
	editorRolePath = "/v2/schema/" + mockpermit.ProjectID + "/" + mockpermit.EnvironmentID +
		"/resources/file/roles/editor"
	conditionsPath  = editorRolePath + "/implicit_grants/conditions"
	conditionsAddr  = "permitio_role_derivation_conditions.editor"
	storedEditor    = "resource_roles/file:editor"
	noDirectRoles   = `{"no_direct_roles_on_object": true}`
	directRolesKept = `{"no_direct_roles_on_object": false}`
)

// newConditionsMock returns a mock that serves everything conditionsConfig
// creates.
func newConditionsMock(t *testing.T) *mockpermit.Server {
	t.Helper()
	return mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRoles,
		mockpermit.ResourceRelations, mockpermit.ImplicitGrants,
		mockpermit.RoleDerivationConditions)
}

// conditionsConfig returns folderManagerFileEditorConfig, the derivation that
// makes folder managers editors of the files in their folders, and the conditions
// of the editor role with no_direct_roles_on_object set to noDirect.
func conditionsConfig(noDirect bool) string {
	return folderManagerFileEditorConfig + `
resource "permitio_role_derivation" "manager_edits_files" {
  resource    = permitio_resource.file.key
  to_role     = permitio_role.editor.key
  on_resource = permitio_resource.folder.key
  role        = permitio_role.manager.key
  linked_by   = permitio_relation.parent.key
}
` + conditionsBlock("permitio_role.editor.key", noDirect,
		"permitio_role_derivation.manager_edits_files")
}

// conditionsBlock returns the conditions of the file role that role names, with
// no_direct_roles_on_object set to noDirect, depending on dependsOn.
func conditionsBlock(role string, noDirect bool, dependsOn ...string) string {
	return fmt.Sprintf(`
resource "permitio_role_derivation_conditions" "editor" {
  resource                  = permitio_resource.file.key
  role                      = %s
  no_direct_roles_on_object = %t

  depends_on = [%s]
}
`, role, noDirect, strings.Join(dependsOn, ", "))
}

// storedWhen checks the conditions the mock keeps on the editor role.
func storedWhen(m *mockpermit.Server, noDirect bool) resource.TestCheckFunc {
	return m.CheckStoredJSON(storedEditor, "granted_to",
		fmt.Sprintf(`{"when":{"no_direct_roles_on_object":%t}}`, noDirect))
}

// TestRoleDerivationConditionsCreateUpdateDestroy sets the conditions of a
// derived role, changes them in place both ways, and checks the exact bodies the
// provider sends, including the one that sets the API's default on destroy.
func TestRoleDerivationConditionsCreateUpdateDestroy(t *testing.T) {
	m := newConditionsMock(t)
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(conditionsAddr, plancheck.ResourceActionUpdate),
		},
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodPut, conditionsPath,
				noDirectRoles, directRolesKept, noDirectRoles, directRolesKept),
		),
		Steps: []resource.TestStep{
			{
				Config: conditionsConfig(true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(conditionsAddr, "resource", "file"),
					resource.TestCheckResourceAttr(conditionsAddr, "role", "editor"),
					resource.TestCheckResourceAttr(conditionsAddr,
						"no_direct_roles_on_object", "true"),
					m.CheckRequests(http.MethodPut, conditionsPath, noDirectRoles),
					storedWhen(m, true),
				),
			},
			{
				Config:           conditionsConfig(false),
				ConfigPlanChecks: update,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(conditionsAddr,
						"no_direct_roles_on_object", "false"),
					storedWhen(m, false),
				),
			},
			{
				Config:           conditionsConfig(true),
				ConfigPlanChecks: update,
				Check:            storedWhen(m, true),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.RoleDerivationConditions)
}

// TestRoleDerivationConditionsChangedOutsideTerraform resets the conditions in
// the mock, as a change in the Permit UI would, and checks that the next plan
// sets them again.
func TestRoleDerivationConditionsChangedOutsideTerraform(t *testing.T) {
	m := newConditionsMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: conditionsConfig(true)},
			{
				PreConfig: func() {
					m.SetStored(storedEditor, map[string]any{
						"granted_to": map[string]any{
							"when": map[string]any{"no_direct_roles_on_object": false},
						},
					})
				},
				Config: conditionsConfig(true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(conditionsAddr,
							plancheck.ResourceActionUpdate),
					},
				},
				Check: storedWhen(m, true),
			},
		},
	})
}

// TestRoleDerivationConditionsCreateErrors checks that conditions on a role that
// no derivation grants, or on a role that does not exist, fail before any PUT,
// with an error that says what to fix.
func TestRoleDerivationConditionsCreateErrors(t *testing.T) {
	withoutDerivation := conditionsBlock("permitio_role.editor.key", true)
	tests := []struct {
		name, config string
		wantErr      *regexp.Regexp
	}{
		{
			name:   "no derivation",
			config: folderManagerFileEditorConfig + withoutDerivation,
			wantErr: wordsThen(`no role derivation grants role "editor" of resource "file"`,
				`Add a permitio_role_derivation with resource = "file" and to_role = "editor", `+
					`and list it in this resource's depends_on`),
		},
		{
			name:   "unknown role",
			config: folderManagerFileEditorConfig + conditionsBlock(`"ghost"`, true),
			wantErr: wordsThen(
				`Unable to create role derivation conditions "file:ghost": 404 Not Found`,
				`Check that "ghost" is a role of resource "file".`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newConditionsMock(t)

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: providerFactories,
				CheckDestroy:             m.CheckEmpty,
				Steps: []resource.TestStep{
					{Config: tt.config, ExpectError: tt.wantErr},
				},
			})

			if got := len(m.Requests(http.MethodPut, conditionsPath)); got != 0 {
				t.Errorf("PUT %s: got %d requests, want none", conditionsPath, got)
			}
		})
	}
}

// TestRoleDerivationConditionsRoleCreatedAgain deletes the editor role and
// creates it again outside Terraform, which leaves it without derivations or
// conditions, and checks that the next plan creates both again rather than
// failing or planning an update the API would refuse.
func TestRoleDerivationConditionsRoleCreatedAgain(t *testing.T) {
	m := newConditionsMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: conditionsConfig(true)},
			{
				PreConfig: func() {
					if err := createEditorAgain(m); err != nil {
						t.Fatal(err)
					}
				},
				Config: conditionsConfig(true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("permitio_role.editor",
							plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(
							"permitio_role_derivation.manager_edits_files",
							plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(conditionsAddr,
							plancheck.ResourceActionCreate),
					},
				},
				Check: storedWhen(m, true),
			},
		},
	})
}

// TestRoleDerivationConditionsDestroyAfterRoleCreatedAgain creates the editor
// role again outside Terraform, without derivations, and checks that destroy,
// which does not refresh first, takes the API's failure to reset conditions the
// role does not have as done.
func TestRoleDerivationConditionsDestroyAfterRoleCreatedAgain(t *testing.T) {
	m := newConditionsMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodPut, conditionsPath, noDirectRoles, directRolesKept),
		),
		Steps: []resource.TestStep{
			{
				Config: conditionsConfig(true),
				Check: func(*terraform.State) error {
					return createEditorAgain(m)
				},
			},
		},
	})
}

// TestRoleDerivationConditionsDeleteFailure answers the destroy's PUT with a 422,
// and the read that follows it with a 500, and checks that the destroy fails with
// both errors and keeps the conditions in state.
func TestRoleDerivationConditionsDeleteFailure(t *testing.T) {
	m := newConditionsMock(t)
	var stopPut, stopGet func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: conditionsConfig(true)},
			{
				PreConfig: func() {
					stopPut = m.FailRequests(http.MethodPut, conditionsPath,
						http.StatusUnprocessableEntity, 0)
					stopGet = m.FailRequests(http.MethodGet, editorRolePath,
						http.StatusInternalServerError, 0)
				},
				Config:  conditionsConfig(true),
				Destroy: true,
				ExpectError: wordsThen(`Unable to delete role derivation conditions `+
					`"file:editor": 422 Unprocessable Entity`,
					`Reading role "editor" of resource "file" to check whether the `+
						`conditions are gone also failed: Unable to read role derivation `+
						`conditions "file:editor": 500 Internal Server Error`),
			},
			{
				PreConfig: func() {
					stopPut()
					stopGet()
				},
				Config:   conditionsConfig(true),
				PlanOnly: true,
			},
		},
	})
}

// TestRoleDerivationConditionsDeleteWhenTheRoleIsGone answers the destroy's PUT
// with a 422 and the read that follows it with a 404, as for a role deleted in
// between, and checks that the destroy succeeds: a role that is gone has no
// conditions left to reset.
func TestRoleDerivationConditionsDeleteWhenTheRoleIsGone(t *testing.T) {
	m := newConditionsMock(t)
	var stopPut, stopGet func()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		AdditionalCLIOptions: &resource.AdditionalCLIOptions{
			Plan: resource.PlanOptions{NoRefresh: true},
		},
		CheckDestroy: func(s *terraform.State) error {
			stopPut()
			stopGet()
			return m.CheckEmpty(s)
		},
		Steps: []resource.TestStep{
			{
				Config: conditionsConfig(true),
				Check: func(*terraform.State) error {
					stopPut = m.FailRequests(http.MethodPut, conditionsPath,
						http.StatusUnprocessableEntity, 0)
					stopGet = m.FailRequests(http.MethodGet, editorRolePath,
						http.StatusNotFound, 0)
					return nil
				},
			},
		},
	})
}

// TestImportRoleDerivationConditionsOfARoleNoDerivationGrants checks that
// importing the conditions of a role that no derivation grants fails, as the
// role has none.
func TestImportRoleDerivationConditionsOfARoleNoDerivationGrants(t *testing.T) {
	m := newConditionsMock(t)
	config := folderManagerFileEditorConfig + conditionsBlock("permitio_role.editor.key", true)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: folderManagerFileEditorConfig},
			{
				Config:        config,
				ResourceName:  conditionsAddr,
				ImportState:   true,
				ImportStateId: "file:editor",
				ExpectError:   regexp.MustCompile(`Cannot import non-existent remote object`),
			},
		},
	})
}

// wordsThen matches each of texts in turn, with anything between them and any run
// of spaces in place of each space, so that it matches the line breaks Terraform
// wraps a diagnostic with.
func wordsThen(texts ...string) *regexp.Regexp {
	patterns := make([]string, len(texts))
	for i, text := range texts {
		patterns[i] = strings.Join(strings.Fields(regexp.QuoteMeta(text)), `\s+`)
	}
	return regexp.MustCompile(strings.Join(patterns, `(?s:.*)`))
}

// createEditorAgain deletes the editor role from the mock and creates it again
// with the attributes folderManagerFileEditorConfig gives it, the way a change
// outside Terraform would. The role comes back without derivations or
// conditions.
func createEditorAgain(m *mockpermit.Server) error {
	m.DeleteStored(storedEditor)
	rolesPath := strings.TrimSuffix(editorRolePath, "/editor")
	request, err := http.NewRequest(http.MethodPost, m.URL+rolesPath, strings.NewReader(
		`{"key": "editor", "name": "Editor", "permissions": ["read"], "extends": []}`))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+mockpermit.APIKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("POST %s: status %s, want 200 OK", rolesPath, response.Status)
	}
	return nil
}
