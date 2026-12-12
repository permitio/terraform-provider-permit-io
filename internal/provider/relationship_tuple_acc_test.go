package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccRelationshipTuple checks against the Permit API that a tuple between a
// folder and a document of one tenant is created with the instances' tenant when
// it sets none, next to a role derivation linked by its relation; that a plan
// after the apply has no changes; that it imports by
// subject_resource:subject_instance:relation:object_resource:object_instance; and
// that destroy deletes it.
func TestAccRelationshipTuple(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	folderKey, documentKey := testID+"-folder", testID+"-doc"
	relationKey, tenantKey := testID+"-parent", testID+"-acme"
	const address = "permitio_relationship_tuple.top_holds_readme"
	config := providerConfig + fmt.Sprintf(`
		resource "permitio_resource" "folder" {
			key     = %[1]q
			name    = "Folder"
			actions = {
				list = { name = "List" }
			}
		}
		resource "permitio_resource" "doc" {
			key     = %[2]q
			name    = "Document"
			actions = {
				read = { name = "Read" }
			}
		}
		resource "permitio_relation" "parent" {
			key              = %[3]q
			name             = "Parent"
			subject_resource = permitio_resource.folder.key
			object_resource  = permitio_resource.doc.key
		}
		resource "permitio_role" "folder_manager" {
			key         = "manager"
			name        = "Manager"
			resource    = permitio_resource.folder.key
			permissions = ["list"]
		}
		resource "permitio_role" "doc_editor" {
			key         = "editor"
			name        = "Editor"
			resource    = permitio_resource.doc.key
			permissions = ["read"]
		}
		resource "permitio_role_derivation" "managers_edit_docs" {
			role        = permitio_role.folder_manager.key
			on_resource = permitio_resource.folder.key
			to_role     = permitio_role.doc_editor.key
			resource    = permitio_resource.doc.key
			linked_by   = permitio_relation.parent.key
		}
		resource "permitio_tenant" "acme" {
			key  = %[4]q
			name = "Acme"
		}
		resource "permitio_resource_instance" "top" {
			key      = "top"
			resource = permitio_resource.folder.key
			tenant   = permitio_tenant.acme.key
		}
		resource "permitio_resource_instance" "readme" {
			key      = "readme"
			resource = permitio_resource.doc.key
			tenant   = permitio_tenant.acme.key
		}
		resource "permitio_relationship_tuple" "top_holds_readme" {
			subject  = "${permitio_resource.folder.key}:${permitio_resource_instance.top.key}"
			relation = permitio_relation.parent.key
			object   = "${permitio_resource.doc.key}:${permitio_resource_instance.readme.key}"
		}`, folderKey, documentKey, relationKey, tenantKey)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(address, "id"),
					resource.TestCheckResourceAttr(address, "subject", folderKey+":top"),
					resource.TestCheckResourceAttr(address, "relation", relationKey),
					resource.TestCheckResourceAttr(address, "object", documentKey+":readme"),
					resource.TestCheckResourceAttr(address, "tenant", tenantKey),
				),
			},
			{
				Config:   config,
				PlanOnly: true,
			},
			{
				ResourceName:      address,
				ImportState:       true,
				ImportStateId:     folderKey + ":top:" + relationKey + ":" + documentKey + ":readme",
				ImportStateVerify: true,
			},
		},
	})
}
