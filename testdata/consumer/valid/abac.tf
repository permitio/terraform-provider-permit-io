# A tenant attribute definition, which ABAC condition sets can reference.
resource "permitio_tenant_attribute" "tier" {
  key         = "tier"
  type        = "string"
  description = "The tenant's subscription tier"
}

resource "permitio_user_set" "engineering" {
  key         = "engineering"
  name        = "Engineering"
  description = "Users in the engineering department"
  conditions = jsonencode({
    allOf = [
      { allOf = [{ "subject.department" = { equals = "engineering" } }] },
    ]
  })
}

resource "permitio_resource_set" "published_documents" {
  key         = "published_documents"
  name        = "Published documents"
  description = "Documents that are published"
  resource    = permitio_resource.document.key
  conditions = jsonencode({
    allOf = [
      { allOf = [{ "resource.published" = { equals = true } }] },
    ]
  })
}

resource "permitio_condition_set_rule" "engineering_reads_published" {
  user_set     = permitio_user_set.engineering.key
  resource_set = permitio_resource_set.published_documents.key
  permission   = "document:read"
}

# With is_role, user_set is a role key: every viewer may read published documents.
resource "permitio_condition_set_rule" "viewers_read_published" {
  user_set     = permitio_role.viewer.key
  is_role      = true
  resource_set = permitio_resource_set.published_documents.key
  permission   = "document:read"
}

# With is_resource, resource_set is a resource key: engineering may list every
# folder.
resource "permitio_condition_set_rule" "engineering_lists_folders" {
  user_set     = permitio_user_set.engineering.key
  resource_set = permitio_resource.folder.key
  is_resource  = true
  permission   = "folder:list"
}
