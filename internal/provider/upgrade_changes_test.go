package provider_test

import (
	"strings"
	"testing"
	"text/template"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/permitio/terraform-provider-permit-io/internal/acctest/mockpermit"
)

// upgradeChangeExpectations has an entry for every object in upgradeChangesTemplate,
// by address: what this build must plan when the configuration v0.0.27 applied is
// changed as the upgrade guide entry in why says to change it for 1.0.
var upgradeChangeExpectations = map[string]upgradeExpectation{
	"permitio_relation.parent":   noChange,
	"permitio_resource.document": noChange,
	"permitio_resource.folder":   noChange,
	"permitio_resource_instance.handbook": {
		action:  plancheck.ResourceActionUpdate,
		changed: []string{"attributes"},
		why:     "B10: removing resource instance attributes clears them",
	},
	"permitio_resource_set.all_documents": noChange,
	"permitio_resource_set.drafts":        noChange,
	"permitio_resource_set.published": {
		action:  plancheck.ResourceActionUpdate,
		changed: []string{"resource"},
		why: "S3: switching resource between the key and the ID of the same resource " +
			"updates the set in place",
	},
	"permitio_resource_set.reviewed": {
		action:  plancheck.ResourceActionUpdate,
		changed: []string{"description"},
		why:     "S9: removing a condition set description clears it",
	},
	"permitio_role.editor": noChange,
	"permitio_role.owner":  noChange,
	"permitio_role.reader": noChange,
	"permitio_role_derivation.owner_edits_documents": {
		action:  plancheck.ResourceActionDestroyBeforeCreate,
		changed: []string{"resource"},
		why:     "S15: a role derivation whose resource was an ID is replaced",
	},
	"permitio_role_derivation.owner_reads_documents": {
		action:  plancheck.ResourceActionDestroyBeforeCreate,
		changed: []string{"to_role"},
		why:     "S15: a role derivation whose to_role was an ID is replaced",
	},
	"permitio_tenant.acme": {
		action:  plancheck.ResourceActionUpdate,
		changed: []string{"attributes"},
		why:     "B10: removing tenant attributes clears them",
	},
	"permitio_user_set.interns": noChange,
	"permitio_user_set.reviewers": {
		action:  plancheck.ResourceActionUpdate,
		changed: []string{"description"},
		why:     "S9: removing a condition set description clears it",
	},
	"permitio_user_set.staff": noChange,
}

// upgradeChildSets are the sets of upgradeChangesTemplate that have a parent.
// Removing parent_id from either plans an update that detaches it (S10).
var upgradeChildSets = []string{"permitio_user_set.interns", "permitio_resource_set.drafts"}

// testUpgradeDocumentedChanges applies upgradeChangesTemplate with v0.0.27, then
// plans with this build what the upgrade guide entries that change a plan describe.
// A configuration that leaves out the parent_id of a set that has a parent must plan
// an update that detaches the set (S10). The configuration that keeps the parents
// and changes the rest of the objects for 1.0 must plan what
// upgradeChangeExpectations says. This build
// then applies it, which must leave nothing to plan, and destroys it.
func testUpgradeDocumentedChanges(t *testing.T) {
	m := mockpermit.New(t, mockpermit.Resources, mockpermit.Roles, mockpermit.ResourceRoles,
		mockpermit.ResourceRelations, mockpermit.ImplicitGrants, mockpermit.ConditionSets,
		mockpermit.Tenants, mockpermit.ResourceInstances)
	upgradeTo := "!= " + upgradeFromV0027
	steps := []resource.TestStep{{
		ExternalProviders: upgradeFromProvider(upgradeFromV0027),
		Config:            upgradeChangesConfig(t, upgradeFromV0027, upgradeChangesStep{}),
	}}
	for _, child := range upgradeChildSets {
		steps = append(steps, resource.TestStep{
			ProtoV6ProviderFactories: upgradeToProvider(),
			Config: upgradeChangesConfig(t, upgradeTo,
				upgradeChangesStep{Upgraded: true, Orphan: child}),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPreRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(child, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(child, tfjsonpath.New("parent_id"),
						knownvalue.Null()),
				},
			},
		})
	}
	steps = append(steps, resource.TestStep{
		ProtoV6ProviderFactories: upgradeToProvider(),
		Config: upgradeChangesConfig(t, upgradeTo,
			upgradeChangesStep{Upgraded: true}),
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{expectUpgradePlan{
				table: "upgradeChangeExpectations",
				want:  upgradeChangeExpectations,
			}},
		},
	})
	resource.UnitTest(t, resource.TestCase{CheckDestroy: m.CheckEmpty, Steps: steps})
}

// upgradeChangesStep is what upgradeChangesTemplate writes for one test step.
type upgradeChangesStep struct {
	// Upgraded writes each object as its upgrade guide entry says to write it for
	// 1.0. Otherwise, each object is written as v0.0.27 applies it.
	Upgraded bool
	// Orphan is the address of the set whose parent_id the configuration leaves out,
	// or empty.
	Orphan string
}

// upgradeChangesConfig returns upgradeChangesTemplate for the step, with the
// provider source and the version constraint.
func upgradeChangesConfig(t *testing.T, version string, step upgradeChangesStep) string {
	t.Helper()
	var config strings.Builder
	config.WriteString(upgradeTerraformBlock(version))
	if err := upgradeChangesTemplate.Execute(&config, step); err != nil {
		t.Fatalf("writing the configuration of %+v: %v", step, err)
	}
	return config.String()
}

// upgradeChangesTemplate is the configuration of testUpgradeDocumentedChanges. A
// comment above an object names the upgrade guide entry it checks.
var upgradeChangesTemplate = template.Must(template.New("upgrade changes").Parse(`
resource "permitio_resource" "folder" {
  key  = "folder"
  name = "Folder"
  actions = {
    list = { name = "List" }
  }
}

resource "permitio_resource" "document" {
  key  = "document"
  name = "Document"
  actions = {
    read = { name = "Read" }
  }
}

resource "permitio_role" "owner" {
  key         = "owner"
  name        = "Owner"
  resource    = permitio_resource.folder.key
  permissions = ["list"]
  extends     = []
}

resource "permitio_role" "editor" {
  key         = "editor"
  name        = "Editor"
  resource    = permitio_resource.document.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_role" "reader" {
  key         = "reader"
  name        = "Reader"
  resource    = permitio_resource.document.key
  permissions = ["read"]
  extends     = []
}

resource "permitio_relation" "parent" {
  key              = "parent"
  name             = "Parent folder"
  subject_resource = permitio_resource.folder.key
  object_resource  = permitio_resource.document.key
}

# S15: v0.0.27 keeps an ID in resource or to_role as written; 1.0 takes keys.
resource "permitio_role_derivation" "owner_edits_documents" {
  resource    = permitio_resource.document.{{if .Upgraded}}key{{else}}id{{end}}
  to_role     = permitio_role.editor.key
  on_resource = permitio_resource.folder.key
  role        = permitio_role.owner.key
  linked_by   = permitio_relation.parent.key
}

resource "permitio_role_derivation" "owner_reads_documents" {
  resource    = permitio_resource.document.key
  to_role     = permitio_role.reader.{{if .Upgraded}}key{{else}}id{{end}}
  on_resource = permitio_resource.folder.key
  role        = permitio_role.owner.key
  linked_by   = permitio_relation.parent.key
}

# S9: the 1.0 configuration leaves out the description.
resource "permitio_user_set" "reviewers" {
  key  = "reviewers"
  name = "Reviewers"
{{- if not .Upgraded}}
  description = "Users who review documents"
{{- end}}
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.team" = { equals = "review" } }] }]
  })
}

resource "permitio_user_set" "staff" {
  key  = "staff"
  name = "Staff"
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.employed" = { equals = true } }] }]
  })
}

# S10: a configuration that leaves out parent_id detaches the set.
resource "permitio_user_set" "interns" {
  key  = "interns"
  name = "Interns"
{{- if ne .Orphan "permitio_user_set.interns"}}
  parent_id = permitio_user_set.staff.id
{{- end}}
  conditions = jsonencode({
    allOf = [{ allOf = [{ "subject.intern" = { equals = true } }] }]
  })
}

# S9: the 1.0 configuration leaves out the description.
resource "permitio_resource_set" "reviewed" {
  key      = "reviewed"
  name     = "Reviewed documents"
  resource = permitio_resource.document.key
{{- if not .Upgraded}}
  description = "Documents someone reviewed"
{{- end}}
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.reviewed" = { equals = true } }] }]
  })
}

# S3: the 1.0 configuration names the same resource by its ID.
resource "permitio_resource_set" "published" {
  key      = "published"
  name     = "Published documents"
  resource = permitio_resource.document.{{if .Upgraded}}id{{else}}key{{end}}
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "published" } }] }]
  })
}

resource "permitio_resource_set" "all_documents" {
  key      = "all_documents"
  name     = "All documents"
  resource = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.kind" = { equals = "document" } }] }]
  })
}

# S10: a configuration that leaves out parent_id detaches the set.
resource "permitio_resource_set" "drafts" {
  key      = "drafts"
  name     = "Drafts"
  resource = permitio_resource.document.key
{{- if ne .Orphan "permitio_resource_set.drafts"}}
  parent_id = permitio_resource_set.all_documents.id
{{- end}}
  conditions = jsonencode({
    allOf = [{ allOf = [{ "resource.status" = { equals = "draft" } }] }]
  })
}

# B10: the 1.0 configuration leaves out the attributes.
resource "permitio_tenant" "acme" {
  key  = "acme"
  name = "Acme"
{{- if not .Upgraded}}
  attributes = jsonencode({ tier = "gold" })
{{- end}}
}

# B10: the 1.0 configuration leaves out the attributes.
resource "permitio_resource_instance" "handbook" {
  key      = "handbook"
  resource = permitio_resource.document.key
  tenant   = permitio_tenant.acme.key
{{- if not .Upgraded}}
  attributes = jsonencode({ pages = 12 })
{{- end}}
}
`))
