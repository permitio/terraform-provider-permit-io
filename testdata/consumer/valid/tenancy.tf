resource "permitio_tenant" "main" {
  key         = "main"
  name        = "Main"
  description = "The default tenant"
  attributes  = jsonencode({ region = "eu" })
}

resource "permitio_resource_instance" "handbook" {
  key        = "handbook"
  resource   = permitio_resource.document.key
  tenant     = permitio_tenant.main.key
  attributes = jsonencode({ title = "Handbook", published = true })
}

resource "permitio_resource_instance" "policies" {
  key      = "policies"
  resource = permitio_resource.folder.key
  tenant   = permitio_tenant.main.key
}

resource "permitio_role_assignment" "alice_admin" {
  user   = data.permitio_user.alice.key
  role   = data.permitio_role.admin.key
  tenant = permitio_tenant.main.key
}

resource "permitio_resource_instance_role_assignment" "alice_edits_handbook" {
  user              = data.permitio_user.alice.key
  role              = permitio_role.document_editor.key
  resource          = permitio_resource.document.key
  resource_instance = permitio_resource_instance.handbook.key
  tenant            = permitio_tenant.main.key
}

# A group of the resource type group, which Permit creates with its member role
# when they do not exist.
resource "permitio_group" "writers" {
  key    = "writers"
  tenant = permitio_tenant.main.key
}

resource "permitio_resource" "team" {
  key  = "team"
  name = "Team"
  actions = {
    view = { name = "View" }
  }
}

# A group of a resource type the configuration manages. Permit adds the type's
# member role.
resource "permitio_group" "editors" {
  key           = "editors"
  tenant        = permitio_tenant.main.key
  resource_type = permitio_resource.team.key
}

resource "permitio_group_resource_instance_role_assignment" "writers_own_policies" {
  group             = permitio_group.writers.key
  role              = permitio_role.folder_owner.key
  resource          = permitio_resource.folder.key
  resource_instance = permitio_resource_instance.policies.key
  tenant            = permitio_tenant.main.key
}

resource "permitio_group" "reviewers" {
  key    = "reviewers"
  tenant = permitio_tenant.main.key
}

# The members of reviewers become members of writers.
resource "permitio_group_nesting" "reviewers_writers" {
  parent_group = permitio_group.reviewers.key
  child_group  = permitio_group.writers.key
}

resource "permitio_group_member" "deploy_bot_reviews" {
  group = permitio_group.reviewers.key
  user  = permitio_user.deploy_bot.key
}

resource "permitio_tenant" "billing_staging" {
  provider = permitio.billing_staging
  key      = "main"
  name     = "Main"
}

# A service account managed as code. Its role assignment refers to its key, so
# Terraform creates the user first.
resource "permitio_user" "deploy_bot" {
  key        = "deploy-bot@example.com"
  email      = "deploy-bot@example.com"
  first_name = "Deploy"
  last_name  = "Bot"
  attributes = jsonencode({ department = "platform" })
}

resource "permitio_role_assignment" "deploy_bot_admin" {
  user   = permitio_user.deploy_bot.key
  role   = data.permitio_role.admin.key
  tenant = permitio_tenant.main.key
}

# The policies folder is the parent of the handbook, through the parent relation.
resource "permitio_relationship_tuple" "policies_holds_handbook" {
  subject  = "${permitio_resource.folder.key}:${permitio_resource_instance.policies.key}"
  relation = permitio_relation.parent.key
  object   = "${permitio_resource.document.key}:${permitio_resource_instance.handbook.key}"
  tenant   = permitio_tenant.main.key
}
