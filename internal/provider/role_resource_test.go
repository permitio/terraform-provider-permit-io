package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/permitio/permit-golang/v2/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/common"
)

func TestAccResources(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	documentKey := testID + "-document"
	fileKey := testID + "-file"
	folderKey := testID + "-folder"
	adminKey := testID + "-admin"
	parentKey := testID + "-parent"
	const (
		doc         = "permitio_resource.document"
		admin       = "permitio_role.admin"
		writer      = "permitio_role.writer"
		proxy       = "permitio_proxy_config.foaz"
		fileAdmin   = "permitio_role.fileAdmin"
		folderAdmin = "permitio_role.folderAdmin"
		parent      = "permitio_relation.parent"
		derivation  = "permitio_role_derivation.folderFileAdmin"
	)
	// documentWithAdmin is the configuration of the steps that update the document
	// and the admin role, with the HCL values of the write action's attributes and
	// of the document's type attributes.
	documentWithAdmin := func(writeAttributes, typeAttributes string) string {
		return providerConfig + fmt.Sprintf(`resource "permitio_resource" "document" {
						key		 = "%[1]s-document"
						name	 = "%[1]s-document"
						description = "a new document"
						actions = {
							"read" = {
								"name" = "read"
								"attributes" = jsonencode({})
							}
							"write" = {		
								"name" = "write"
								"attributes" = %[2]s
							}
							"delete" = {		
								"name" = "delete"
								"description" = "delete a document"
								"attributes" = jsonencode({ risk = "high" })
							}
						}
						attributes = {
							"created_at" = {
								"description" = "creation time of the document"
							  	"type"        = "number"
							}
							"content" = {
								"description" = "the content of the document"
								"type"        = "string"
							}
							"author" = {
								"description" = "who wrote the document"
								"type"        = "object_array"
							}
							"history" = {
								"type" = "object"
							}
						}
						type_attributes = %[3]s
					}
					resource "permitio_role" "admin" {
							  key         = "%[1]s-admin"
							  name        = "admin"	
							  description = "a new admin"	
							  permissions = [
								"%[1]s-document:read",
								"%[1]s-document:write",
								"%[1]s-document:delete",
							  ]
							  attributes  = jsonencode({})
								depends_on = [
								"permitio_resource.document"
							  ]
							  }`, testID, writeAttributes, typeAttributes)
	}
	// filesAndFolders is the configuration of the steps with the file and folder
	// resources, their roles and a derivation, with the HCL line of the file admin
	// role's attributes, which may be empty.
	filesAndFolders := func(fileAdminAttributes string) string {
		return providerConfig + fmt.Sprintf(`resource "permitio_resource" "file" {
				key  = "%[1]s-file"
				name = "%[1]s-file"
				actions = {
				"create" = {
				"name" = "Create"
			}
				"read" = {
				"name" = "Read"
			}
				"update" = {
				"name" = "Update"
			}
				"delete" = {
				"name" = "Delete"
			}
			}
			attributes = {
				"created_at" = {
					"description" = "creation time of the document"
					"type"        = "time"
					}
				}
			}
				resource "permitio_resource" "folder" {
				key  = "%[1]s-folder"
				name = "%[1]s-folder"
				actions = {
				"create" = {
				"name" = "Create"
			}
				"list" = {
				"name" = "List"
			}
				"modify" = {
				"name" = "Modify"
			}
				"delete" = {
				"name" = "Delete"
			}
			}
			attributes = {
				"created_at" = {
					"description" = "creation time of the document"
					"type"        = "time"
					}
				}
			}

				resource "permitio_relation" "parent" {
				key              = "%[1]s-parent"
				name             = "parent of"
				subject_resource = permitio_resource.folder.key
				object_resource  = permitio_resource.file.key
			}
			
				resource "permitio_role" "fileAdmin" {
				key         = "%[1]s-admin"
				name        = "Administrator"
				description = "Administrator access to files"
				permissions = ["read", "create", "update", "delete"]
				extends     = []
				%[2]s
				resource    = permitio_resource.file.key
				depends_on = [
				permitio_resource.file,
			]
			}
			
				resource "permitio_role" "folderAdmin" {
				key         = "%[1]s-admin"
				name        = "Administrator"
				description = "Administrator access to folders"
				permissions = ["create", "list", "modify", "delete"]
				extends     = []
				resource    = permitio_resource.folder.key
				depends_on = [
				permitio_resource.folder,
			]
			}
			
				resource "permitio_role_derivation" "folderFileAdmin" {
				resource    = permitio_resource.file.key
				to_role        = permitio_role.fileAdmin.key
				on_resource = permitio_resource.folder.key
				role     = permitio_role.folderAdmin.key
				linked_by   = permitio_relation.parent.key
			}`, testID, fileAdminAttributes)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			// Read testing
			{
				Config: providerConfig + fmt.Sprintf(`resource "permitio_resource" "document" {
						key		 = "%s-document"
						name	 = "%s-document"
						description = "a new document"
						actions = {
								"read" = {
									"name" = "read"
									"attributes" = jsonencode({ risk = "low", weight = 2 })
								}
								"write" = {		
									"name" = "write"
								}
						}
						attributes = {
							"created_at" = {
								"description" = "creation time of the document"
							  	"type"        = "time"
							}
							"author" = {
								"description" = "who wrote the document"
								"type"        = "object"
							}
							"history" = {
								"type" = "object_array"
							}
						}
						type_attributes = jsonencode({ team = "docs", owner = { id = 7 } })
					}
					resource "permitio_role" "admin" {
						  key         = "%s-admin"
						  name        = "admin"	
						  description = "a new admin"	
						  permissions = ["%s-document:read"]
						  attributes  = jsonencode({ tier = "gold", level = 3 })
							depends_on = [
							"permitio_resource.document"
						  ]	
					  }
					resource "permitio_role" "writer" {
							  key         = "%s-writer"
							  name        = "writer"
							  description = "a new writer"
							  permissions = [
								"%s-document:write"
							  ]
							  extends = [
								"%s-admin"
							  ]
							  depends_on = [
								"permitio_role.admin",
								"permitio_resource.document"
							  ]		
							}`, testID, testID, testID, testID, testID, testID, testID),
				Check: resource.ComposeAggregateTestCheckFunc(
					// Document Resource tests
					resource.TestCheckResourceAttr(doc, "key", documentKey),
					resource.TestCheckResourceAttr(doc, "name", documentKey),
					resource.TestCheckResourceAttr(doc, "description", "a new document"),
					resource.TestCheckResourceAttr(doc, "actions.read.name", "read"),
					resource.TestCheckResourceAttr(doc, "actions.read.attributes",
						`{"risk":"low","weight":2}`),
					resource.TestCheckNoResourceAttr(doc, "actions.write.attributes"),
					resource.TestCheckResourceAttr(doc, "attributes.created_at.type", "time"),
					resource.TestCheckResourceAttr(doc, "attributes.created_at.description",
						"creation time of the document"),
					resource.TestCheckResourceAttr(doc, "attributes.author.type", "object"),
					resource.TestCheckResourceAttr(doc, "attributes.author.description",
						"who wrote the document"),
					resource.TestCheckResourceAttr(doc, "attributes.history.type",
						"object_array"),
					resource.TestCheckResourceAttr(doc, "type_attributes",
						`{"owner":{"id":7},"team":"docs"}`),
					// Admin Role tests
					resource.TestCheckResourceAttr(admin, "key", testID+"-admin"),
					resource.TestCheckResourceAttr(admin, "name", "admin"),
					resource.TestCheckResourceAttr(admin, "description", "a new admin"),
					resource.TestCheckResourceAttr(admin, "permissions.#", "1"),
					resource.TestCheckResourceAttr(admin, "permissions.0", documentKey+":read"),
					resource.TestCheckResourceAttr(admin, "attributes",
						`{"level":3,"tier":"gold"}`),
					// Writer Role tests
					resource.TestCheckResourceAttr(writer, "key", testID+"-writer"),
					resource.TestCheckResourceAttr(writer, "name", "writer"),
					resource.TestCheckResourceAttr(writer, "description", "a new writer"),
					resource.TestCheckResourceAttr(writer, "permissions.#", "1"),
					resource.TestCheckResourceAttr(writer, "permissions.0", documentKey+":write"),
				),
			},
			{
				// Clears the read action's attributes, sets the write action's,
				// creates the delete action with attributes and changes the type
				// attributes.
				Config: documentWithAdmin(`jsonencode({ risk = "medium" })`,
					`jsonencode({ team = "platform" })`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					// Document Resource tests
					resource.TestCheckResourceAttr(doc, "key", documentKey),
					resource.TestCheckResourceAttr(doc, "actions.delete.name", "delete"),
					resource.TestCheckResourceAttr(doc, "actions.delete.description",
						"delete a document"),
					resource.TestCheckResourceAttr(doc, "actions.read.attributes", `{}`),
					resource.TestCheckResourceAttr(doc, "actions.write.attributes",
						`{"risk":"medium"}`),
					resource.TestCheckResourceAttr(doc, "actions.delete.attributes",
						`{"risk":"high"}`),
					resource.TestCheckResourceAttr(doc, "attributes.created_at.type", "number"),
					resource.TestCheckResourceAttr(doc, "attributes.created_at.description",
						"creation time of the document"),
					resource.TestCheckResourceAttr(doc, "attributes.content.type", "string"),
					resource.TestCheckResourceAttr(doc, "attributes.content.description",
						"the content of the document"),
					resource.TestCheckResourceAttr(doc, "attributes.author.type",
						"object_array"),
					resource.TestCheckResourceAttr(doc, "attributes.history.type", "object"),
					resource.TestCheckResourceAttr(doc, "type_attributes",
						`{"team":"platform"}`),
					// Admin Role tests
					resource.TestCheckResourceAttr(admin, "key", testID+"-admin"),
					resource.TestCheckResourceAttr(admin, "permissions.#", "3"),
					// jsonencode({}) clears the attributes.
					resource.TestCheckResourceAttr(admin, "attributes", `{}`),
				),
			},
			{
				// Clears the type attributes.
				Config: documentWithAdmin(`jsonencode({ risk = "high", audited = true })`,
					`jsonencode({})`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(doc, "actions.read.attributes", `{}`),
					resource.TestCheckResourceAttr(doc, "actions.write.attributes",
						`{"audited":true,"risk":"high"}`),
					resource.TestCheckResourceAttr(doc, "actions.delete.attributes",
						`{"risk":"high"}`),
					resource.TestCheckResourceAttr(doc, "type_attributes", `{}`),
				),
			},
			{
				Config: providerConfig + fmt.Sprintf(`resource "permitio_proxy_config" "foaz" {
				  key            = "%s-foaz"
				  name           = "Boaz"
				  auth_mechanism = "Basic"
				  auth_secret = {
					basic = "hello:world"
				  }
				  mapping_rules = [
					{
					  url         = "https://example.com/documents"
					  http_method = "post"
					  resource    = "%s-document"
					  action      = "read"
					},
					{
					  url         = "https://example.com/documents/{project_id}"
					  http_method = "delete"
					  resource    = "%s-document"
					  action      = "delete"
					}
				  ]
				}`, testID, testID, testID),
				Check: resource.ComposeAggregateTestCheckFunc(
					// Proxy Config tests
					resource.TestCheckResourceAttr(proxy, "key", testID+"-foaz"),
					resource.TestCheckResourceAttr(proxy, "name", "Boaz"),
					resource.TestCheckResourceAttr(proxy, "auth_mechanism", "Basic"),
					resource.TestCheckResourceAttr(proxy, "auth_secret.basic", "hello:world"),
					resource.TestCheckResourceAttr(proxy, "mapping_rules.#", "2"),
				),
			},
			{
				Config: providerConfig + fmt.Sprintf(`resource "permitio_proxy_config" "foaz" {
					  key            = "%s-foaz"
					  name           = "Boaz"
					  auth_mechanism = "Basic"
					  auth_secret = {
						basic = "hello:world"
					  }
					  mapping_rules = [
						{
						  url         = "https://example.com/documents"
						  http_method = "post"
						  resource    = "%s-document"
						  action      = "read"
						},
						{
						  url         = "https://example.com/documents/{project_id}"
						  http_method = "delete"
						  resource    = "%s-document"
						  action      = "delete"
						},
						{
						  url         = "https://example.com/documents/{project_id}"
						  http_method = "get"
						  resource    = "%s-document"
						  action      = "read"
						},
						{
						  url         = "https://example.com/documents/{project_id}"
						  http_method = "put"
						  resource    = "%s-document"
						  action      = "update"
						  headers = {
							"x-update-id" : "foaz"
						  }
						}
					  ]
				}`, testID, testID, testID, testID, testID),
				Check: resource.ComposeAggregateTestCheckFunc(
					// Proxy Config tests
					resource.TestCheckResourceAttr(proxy, "key", testID+"-foaz"),
					resource.TestCheckResourceAttr(proxy, "name", "Boaz"),
					resource.TestCheckResourceAttr(proxy, "auth_mechanism", "Basic"),
					resource.TestCheckResourceAttr(proxy, "auth_secret.basic", "hello:world"),
					resource.TestCheckResourceAttr(proxy, "mapping_rules.#", "4"),
				),
			},
			{
				Config: filesAndFolders(
					`attributes = jsonencode({ scope = "files", reviewers = ["legal"] })`),
				// The file and folder roles share a key, and the folder's grants the
				// file's through the parent relation.
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(fileAdmin, "key", adminKey),
					resource.TestCheckResourceAttr(fileAdmin, "resource", fileKey),
					resource.TestCheckResourceAttr(fileAdmin, "description",
						"Administrator access to files"),
					resource.TestCheckResourceAttr(fileAdmin, "permissions.#", "4"),
					resource.TestCheckResourceAttr(fileAdmin, "attributes",
						`{"reviewers":["legal"],"scope":"files"}`),
					resource.TestCheckNoResourceAttr(folderAdmin, "attributes"),
					resource.TestCheckTypeSetElemAttr(fileAdmin, "permissions.*", "read"),
					resource.TestCheckTypeSetElemAttr(fileAdmin, "permissions.*", "create"),
					resource.TestCheckTypeSetElemAttr(fileAdmin, "permissions.*", "update"),
					resource.TestCheckTypeSetElemAttr(fileAdmin, "permissions.*", "delete"),
					resource.TestCheckResourceAttr(folderAdmin, "key", adminKey),
					resource.TestCheckResourceAttr(folderAdmin, "resource", folderKey),
					resource.TestCheckResourceAttr(folderAdmin, "description",
						"Administrator access to folders"),
					resource.TestCheckResourceAttr(folderAdmin, "permissions.#", "4"),
					resource.TestCheckTypeSetElemAttr(folderAdmin, "permissions.*", "create"),
					resource.TestCheckTypeSetElemAttr(folderAdmin, "permissions.*", "list"),
					resource.TestCheckTypeSetElemAttr(folderAdmin, "permissions.*", "modify"),
					resource.TestCheckTypeSetElemAttr(folderAdmin, "permissions.*", "delete"),
					resource.TestCheckResourceAttr(parent, "key", parentKey),
					resource.TestCheckResourceAttr(parent, "subject_resource", folderKey),
					resource.TestCheckResourceAttr(parent, "object_resource", fileKey),
					resource.TestCheckResourceAttr(derivation, "resource", fileKey),
					resource.TestCheckResourceAttr(derivation, "to_role", adminKey),
					resource.TestCheckResourceAttr(derivation, "on_resource", folderKey),
					resource.TestCheckResourceAttr(derivation, "role", adminKey),
					resource.TestCheckResourceAttr(derivation, "linked_by", parentKey),
					testAccCheckRoleGrantedTo(t, fileKey, adminKey, models.DerivedRoleRuleRead{
						Role:             adminKey,
						OnResource:       folderKey,
						LinkedByRelation: parentKey,
					}),
				),
			},
			{
				// jsonencode({}) clears a resource role's attributes.
				Config: filesAndFolders(`attributes = jsonencode({})`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(fileAdmin, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(fileAdmin, "attributes", `{}`),
					resource.TestCheckResourceAttr(fileAdmin, "permissions.#", "4"),
				),
			},
		},
	})
}

// TestAccRoleDerivation covers derivations with distinct role keys on the two resources:
// folder admins (`role` on `on_resource`) get the file admin role (`to_role` on
// `resource`). It checks the grant through the API, so it fails if the provider sends
// role and to_role the other way round, and it checks that a derivation deleted
// outside Terraform is planned for re-creation instead of failing the refresh.
func TestAccRoleDerivation(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	fileKey := testID + "-file"
	folderKey := testID + "-folder"
	parentKey := testID + "-parent"
	fileAdminKey := testID + "-admin"
	folderAdminKey := testID + "-folder-admin"
	const address = "permitio_role_derivation.folderFileAdmin"

	config := providerConfig + fmt.Sprintf(`
		resource "permitio_resource" "file" {
			key  = %[1]q
			name = %[1]q
			actions = {
				"read" = { "name" = "Read" }
			}
			attributes = {}
		}
		resource "permitio_resource" "folder" {
			key  = %[2]q
			name = %[2]q
			actions = {
				"read" = { "name" = "Read" }
			}
			attributes = {}
		}
		resource "permitio_relation" "parent" {
			key              = %[3]q
			name             = "parent of"
			subject_resource = permitio_resource.folder.key
			object_resource  = permitio_resource.file.key
		}
		resource "permitio_role" "fileAdmin" {
			key         = %[4]q
			name        = "File Administrator"
			permissions = ["read"]
			resource    = permitio_resource.file.key
		}
		resource "permitio_role" "folderAdmin" {
			key         = %[5]q
			name        = "Folder Administrator"
			permissions = ["read"]
			resource    = permitio_resource.folder.key
		}
		resource "permitio_role_derivation" "folderFileAdmin" {
			role        = permitio_role.folderAdmin.key
			on_resource = permitio_resource.folder.key
			to_role     = permitio_role.fileAdmin.key
			resource    = permitio_resource.file.key
			linked_by   = permitio_relation.parent.key
		}`, fileKey, folderKey, parentKey, fileAdminKey, folderAdminKey)

	grant := models.DerivedRoleRuleRead{
		Role:             folderAdminKey,
		OnResource:       folderKey,
		LinkedByRelation: parentKey,
	}
	checks := resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(address, "role", folderAdminKey),
		resource.TestCheckResourceAttr(address, "on_resource", folderKey),
		resource.TestCheckResourceAttr(address, "to_role", fileAdminKey),
		resource.TestCheckResourceAttr(address, "resource", fileKey),
		resource.TestCheckResourceAttr(address, "linked_by", parentKey),
		testAccCheckRoleGrantedTo(t, fileKey, fileAdminKey, grant),
	)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  checks,
			},
			{
				ResourceName: address,
				ImportState:  true,
				ImportStateId: strings.Join([]string{
					fileKey, fileAdminKey, folderKey, folderAdminKey, parentKey,
				}, ":"),
				ImportStateVerify: true,
				// A role derivation has no id attribute.
				ImportStateVerifyIdentifierAttribute: "to_role",
			},
			{
				ResourceName:      "permitio_relation.parent",
				ImportState:       true,
				ImportStateId:     fileKey + ":" + parentKey,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "permitio_resource.file",
				ImportState:       true,
				ImportStateId:     fileKey,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "permitio_role.fileAdmin",
				ImportState:       true,
				ImportStateId:     fileKey + ":" + fileAdminKey,
				ImportStateVerify: true,
			},
			{
				PreConfig: func() {
					client, err := testAccPermitClient()
					if err != nil {
						t.Fatalf("building the client to delete the role derivation: %v", err)
					}
					err = client.ImplicitGrants.Delete(
						t.Context(), fileKey, fileAdminKey, models.DerivedRoleRuleDelete{
							Role:             grant.Role,
							OnResource:       grant.OnResource,
							LinkedByRelation: grant.LinkedByRelation,
						})
					if err != nil {
						t.Fatalf("deleting role derivation outside Terraform: %v", err)
					}
				},
				Config: config,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionCreate),
					},
				},
				Check: checks,
			},
		},
	})
}

// testAccCheckRoleGrantedTo checks through the API that roleKey on resourceKey is
// derived from want.Role on want.OnResource via want.LinkedByRelation.
func testAccCheckRoleGrantedTo(
	t *testing.T, resourceKey, roleKey string, want models.DerivedRoleRuleRead,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to check role %s/%s: %w",
				resourceKey, roleKey, err)
		}
		role, err := client.ResourceRoles.Get(t.Context(), resourceKey, roleKey)
		if err != nil {
			return fmt.Errorf("getting role %s/%s: %w", resourceKey, roleKey, err)
		}
		if role.GrantedTo != nil {
			for _, got := range role.GrantedTo.UsersWithRole {
				if got.Role == want.Role && got.OnResource == want.OnResource &&
					got.LinkedByRelation == want.LinkedByRelation {
					return nil
				}
			}
		}
		return fmt.Errorf("role %s/%s is not derived from %s on %s via %s",
			resourceKey, roleKey, want.Role, want.OnResource, want.LinkedByRelation)
	}
}

// TestAccRoleActionGroupPermissions checks against the Permit API that roles whose
// permissions grant an action group apply and then plan no changes: a resource role
// lists the group by its key, and a top-level role as resource_key:group_key. The
// roles refer to the key of a permitio_resource_action_group, so Terraform creates
// the group before them and deletes it after them. When Permit holds another group
// grant on the resource role, made outside Terraform, the plan updates the role and
// the apply removes that grant.
func TestAccRoleActionGroupPermissions(t *testing.T) {
	testID := acctest.RandomWithPrefix(testAccKeyPrefix)
	documentKey := testID + "-doc"
	editorKey := testID + "-editor"
	managerKey := testID + "-manager"
	editorsKey := testID + "-editors"
	reviewersKey := testID + "-reviewers"
	const (
		editor  = "permitio_role.editor"
		manager = "permitio_role.manager"
	)
	documentConfig := providerConfig + fmt.Sprintf(`
		resource "permitio_resource" "doc" {
			key  = %q
			name = "Document"
			actions = {
				read  = { name = "Read" }
				write = { name = "Write" }
			}
		}`, documentKey)
	rolesConfig := documentConfig + fmt.Sprintf(`
		resource "permitio_resource_action_group" "editors" {
			resource = permitio_resource.doc.key
			key      = %[3]q
			name     = "Editors"
			actions  = ["read", "write"]
		}
		resource "permitio_role" "editor" {
			key         = %[1]q
			name        = "Editor"
			resource    = permitio_resource.doc.key
			permissions = ["read", permitio_resource_action_group.editors.key]
		}
		resource "permitio_role" "manager" {
			key  = %[2]q
			name = "Manager"
			permissions = [
				"${permitio_resource.doc.key}:read",
				"${permitio_resource.doc.key}:${permitio_resource_action_group.editors.key}",
			]
		}`, editorKey, managerKey, editorsKey)
	grantReadAndEditors := resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckResourceAttr(editor, "permissions.#", "2"),
		resource.TestCheckTypeSetElemAttr(editor, "permissions.*", "read"),
		resource.TestCheckTypeSetElemAttr(editor, "permissions.*", editorsKey),
		resource.TestCheckResourceAttr(manager, "permissions.#", "2"),
		resource.TestCheckTypeSetElemAttr(manager, "permissions.*", documentKey+":read"),
		resource.TestCheckTypeSetElemAttr(manager, "permissions.*",
			documentKey+":"+editorsKey),
		testAccCheckResourceRolePermissions(t, documentKey, editorKey, "read", editorsKey),
	)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(
			testAccCheckDestroy,
			testAccCheckActionGroupsGone(documentKey, editorsKey, reviewersKey),
		),
		Steps: []resource.TestStep{
			{
				Config: documentConfig,
			},
			{
				Config: rolesConfig,
				Check:  grantReadAndEditors,
			},
			{
				Config:   rolesConfig,
				PlanOnly: true,
			},
			{
				PreConfig: func() {
					testAccCreateActionGroup(t, documentKey, reviewersKey, "read")
					_, err := testAccClient(t).ResourceRoles.AssignPermissions(t.Context(),
						documentKey, editorKey, []string{reviewersKey})
					if err != nil {
						t.Fatalf("granting %s to %s:%s outside Terraform: %v",
							reviewersKey, documentKey, editorKey, err)
					}
				},
				Config: rolesConfig,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(editor, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(manager, plancheck.ResourceActionNoop),
					},
				},
				Check: grantReadAndEditors,
			},
		},
	})
}

// testAccCreateActionGroup creates an action group of a resource through the API,
// as a change made outside Terraform. The group is deleted when the test ends, even
// when it fails; one already deleted with its resource is not an error.
func testAccCreateActionGroup(t *testing.T, resourceKey, key string, actions ...string) {
	t.Helper()
	client := testAccClient(t)
	t.Cleanup(func() {
		// The test's context is canceled before cleanup runs.
		err := client.ResourceActionGroups.Delete(context.WithoutCancel(t.Context()),
			resourceKey, key)
		if err != nil && !common.IsNotFoundErr(err) {
			t.Errorf("deleting action group %s of %s: %v", key, resourceKey, err)
		}
	})
	group := models.ResourceActionGroupCreate{Key: key, Name: key, Actions: actions}
	if _, err := client.ResourceActionGroups.Create(t.Context(), resourceKey,
		group); err != nil {
		t.Fatalf("creating action group %s of %s: %v", key, resourceKey, err)
	}
}

// testAccCheckResourceRolePermissions checks through the API that the role of the
// resource grants exactly the permissions in want, in any order.
func testAccCheckResourceRolePermissions(
	t *testing.T, resourceKey, roleKey string, want ...string,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client to check role %s:%s: %w",
				resourceKey, roleKey, err)
		}
		role, err := client.ResourceRoles.Get(t.Context(), resourceKey, roleKey)
		if err != nil {
			return fmt.Errorf("getting role %s:%s: %w", resourceKey, roleKey, err)
		}
		got := slices.Sorted(slices.Values(role.Permissions))
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			return fmt.Errorf("role %s:%s grants %q in Permit, want %q",
				resourceKey, roleKey, got, want)
		}
		return nil
	}
}

// testAccCheckActionGroupsGone is a CheckDestroy function that fails while the API
// still has one of the action groups of the resource.
func testAccCheckActionGroupsGone(resourceKey string, keys ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		client, err := testAccPermitClient()
		if err != nil {
			return fmt.Errorf("building the client for the action group destroy check: %w", err)
		}
		for _, key := range keys {
			_, err := client.ResourceActionGroups.Get(context.Background(), resourceKey, key)
			exists, err := testAccExistsFromErr(err)
			if err != nil {
				return fmt.Errorf("checking that action group %s of %s was deleted: %w",
					key, resourceKey, err)
			}
			if exists {
				return fmt.Errorf("action group %s of %s still exists in Permit after destroy",
					key, resourceKey)
			}
		}
		return nil
	}
}
