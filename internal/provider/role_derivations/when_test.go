package role_derivations_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

const (
	whenDerivationAddr = "permitio_role_derivation.manager_edits_files"
	whenTrueBody       = `{"role":"manager","on_resource":"folder","linked_by_relation":"parent",` +
		`"when":{"no_direct_roles_on_object":true}}`
	whenFalseBody = `{"role":"manager","on_resource":"folder","linked_by_relation":"parent",` +
		`"when":{"no_direct_roles_on_object":false}}`
)

// whenMock returns a mock that serves everything derivationWhenConfig creates.
func whenMock(t *testing.T) *mockpermit.Server {
	t.Helper()
	return mockpermit.New(t, mockpermit.Resources, mockpermit.ResourceRoles,
		mockpermit.ResourceRelations, mockpermit.ImplicitGrants)
}

// derivationWhenConfig returns folderManagerFileEditorConfig and the derivation
// that makes folder managers editors of the files in their folders, with the when
// block that block gives inside it ("" for no block).
func derivationWhenConfig(block string) string {
	return folderManagerFileEditorConfig + `
resource "permitio_role_derivation" "manager_edits_files" {
  resource    = permitio_resource.file.key
  to_role     = permitio_role.editor.key
  on_resource = permitio_resource.folder.key
  role        = permitio_role.manager.key
  linked_by   = permitio_relation.parent.key
` + block + `}
`
}

// whenBlock returns a when block that sets no_direct_roles_on_object to noDirect.
func whenBlock(noDirect bool) string {
	return fmt.Sprintf("  when = {\n    no_direct_roles_on_object = %t\n  }\n", noDirect)
}

// TestRoleDerivationWhenCreate creates a derivation with no_direct_roles_on_object
// set to true, checks the exact request body carries the when block, and that the
// same configuration then plans clean, so the value reads back without a perpetual
// diff.
func TestRoleDerivationWhenCreate(t *testing.T) {
	m := whenMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodDelete, implicitGrantsPath, managerBody),
		),
		Steps: []resource.TestStep{
			{
				Config: derivationWhenConfig(whenBlock(true)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(whenDerivationAddr,
						"when.no_direct_roles_on_object", "true"),
					m.CheckRequests(http.MethodPost, implicitGrantsPath, whenTrueBody),
				),
			},
			{
				Config:   derivationWhenConfig(whenBlock(true)),
				PlanOnly: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ImplicitGrants)
}

// TestRoleDerivationWhenFalseRoundTrips sets no_direct_roles_on_object explicitly
// to false, Permit's default, and checks that the block reads back as a set value
// rather than null, so the configuration plans clean instead of diffing against a
// null state.
func TestRoleDerivationWhenFalseRoundTrips(t *testing.T) {
	m := whenMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodDelete, implicitGrantsPath, managerBody),
		),
		Steps: []resource.TestStep{
			{
				Config: derivationWhenConfig(whenBlock(false)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(whenDerivationAddr,
						"when.no_direct_roles_on_object", "false"),
					m.CheckRequests(http.MethodPost, implicitGrantsPath, whenFalseBody),
				),
			},
			{
				Config:   derivationWhenConfig(whenBlock(false)),
				PlanOnly: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ImplicitGrants)
}

// TestRoleDerivationWithoutWhenPlansClean leaves the when block out, as a
// configuration written before the block existed does. The provider omits when
// from the request, keeps the block null even though the API returns the default,
// and the configuration plans clean.
func TestRoleDerivationWithoutWhenPlansClean(t *testing.T) {
	m := whenMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			m.CheckRequests(http.MethodDelete, implicitGrantsPath, managerBody),
		),
		Steps: []resource.TestStep{
			{
				Config: derivationWhenConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(whenDerivationAddr,
						"when.no_direct_roles_on_object"),
					m.CheckRequests(http.MethodPost, implicitGrantsPath, managerBody),
				),
			},
			{
				Config:   derivationWhenConfig(""),
				PlanOnly: true,
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ImplicitGrants)
}

// TestRoleDerivationWhenDrift creates a derivation with when set to true, resets
// its when to false in the mock the way a change outside Terraform would, and
// checks that the next plan replaces the derivation rather than leaving it alone.
func TestRoleDerivationWhenDrift(t *testing.T) {
	m := whenMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{Config: derivationWhenConfig(whenBlock(true))},
			{
				PreConfig: func() {
					if err := regrantWhenOutsideTerraform(m, false); err != nil {
						t.Fatal(err)
					}
				},
				Config:             derivationWhenConfig(whenBlock(true)),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(whenDerivationAddr,
							plancheck.ResourceActionReplace),
					},
				},
			},
		},
	})
}

// TestRoleDerivationWhenChangeForcesReplacement changes no_direct_roles_on_object
// from false to true and checks that the derivation is replaced, with the exact
// create and delete bodies of the replacement.
func TestRoleDerivationWhenChangeForcesReplacement(t *testing.T) {
	m := whenMock(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			m.CheckEmpty,
			// The replacement deletes the first derivation, destroy the second.
			m.CheckRequests(http.MethodDelete, implicitGrantsPath, managerBody, managerBody),
		),
		Steps: []resource.TestStep{
			{
				Config: derivationWhenConfig(whenBlock(false)),
				Check:  m.CheckRequests(http.MethodPost, implicitGrantsPath, whenFalseBody),
			},
			{
				Config: derivationWhenConfig(whenBlock(true)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(whenDerivationAddr,
							plancheck.ResourceActionReplace),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(whenDerivationAddr,
						"when.no_direct_roles_on_object", "true"),
					m.CheckRequests(http.MethodPost, implicitGrantsPath, whenFalseBody, whenTrueBody),
					m.CheckRequests(http.MethodDelete, implicitGrantsPath, managerBody),
				),
			},
		},
	})

	m.AssertRoutesHit(mockpermit.ImplicitGrants)
}

// TestImportedRoleDerivationWithWhenPlansNoChange imports a derivation created
// outside Terraform with a non-default when, and checks that the import captures
// no_direct_roles_on_object and the next plan leaves the derivation alone.
func TestImportedRoleDerivationWithWhenPlansNoChange(t *testing.T) {
	m := whenMock(t)
	config := derivationWhenConfig(whenBlock(true))

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: providerFactories,
		CheckDestroy:             m.CheckEmpty,
		Steps: []resource.TestStep{
			{
				Config: folderManagerFileEditorConfig,
				Check: func(*terraform.State) error {
					return grantOutsideTerraform(m, whenTrueBody)
				},
			},
			{
				Config:             config,
				ResourceName:       whenDerivationAddr,
				ImportState:        true,
				ImportStatePersist: true,
				ImportStateId:      "file:editor:folder:manager:parent",
			},
			{
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(whenDerivationAddr,
							plancheck.ResourceActionNoop),
					},
				},
				Check: resource.TestCheckResourceAttr(whenDerivationAddr,
					"when.no_direct_roles_on_object", "true"),
			},
		},
	})
}

// regrantWhenOutsideTerraform deletes the manager derivation and creates it again
// with no_direct_roles_on_object set to noDirect, the way a change in the Permit
// UI would, and fails unless the mock answers.
func regrantWhenOutsideTerraform(m *mockpermit.Server, noDirect bool) error {
	if err := grantRequest(m, http.MethodDelete, managerBody, http.StatusNoContent); err != nil {
		return err
	}
	body := fmt.Sprintf(`{"role":"manager","on_resource":"folder","linked_by_relation":"parent",`+
		`"when":{"no_direct_roles_on_object":%t}}`, noDirect)
	return grantRequest(m, http.MethodPost, body, http.StatusOK)
}

// grantRequest sends an implicit grant request with method and body to the mock
// and fails unless the status is want.
func grantRequest(m *mockpermit.Server, method, body string, want int) error {
	request, err := http.NewRequest(method, m.URL+implicitGrantsPath, strings.NewReader(body))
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
	if response.StatusCode != want {
		return fmt.Errorf("%s %s: status %s, want %d", method, implicitGrantsPath,
			response.Status, want)
	}
	return nil
}
