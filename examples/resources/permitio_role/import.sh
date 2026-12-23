# Import a top-level role using the format: role_key. A role that already exists in
# Permit, such as a default admin, editor or viewer role, is imported rather than
# created: creating it fails.
terraform import permitio_role.admin admin

# Import a resource-level role using the format: resource_key:role_key
# A key that contains ":" cannot be imported.
terraform import permitio_role.document_owner document:owner
