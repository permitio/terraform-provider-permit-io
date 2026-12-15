# Import the conditions of a derived role using the format: resource:role
# For example, file:editor is the editor role of the file resource. Both parts
# are keys. Import fails for a role that no role derivation grants.
terraform import permitio_role_derivation_conditions.file_editors file:editor
