# Import a top-level role using the format: role_key
terraform import permitio_role.admin admin

# Import a resource-level role using the format: resource_key:role_key
# A key that contains ":" cannot be imported.
terraform import permitio_role.document_owner document:owner
