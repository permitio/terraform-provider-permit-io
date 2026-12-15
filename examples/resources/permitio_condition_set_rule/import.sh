# Import a condition set rule using the format: user_set,permission,resource_set
# The permission is resource_key:action_key. A key that contains "," cannot be
# imported.
terraform import permitio_condition_set_rule.example admins,document:read,sensitive-docs

# A rule that sets is_role, is_resource or both takes a fourth part that names
# them: is_role, is_resource or is_role+is_resource.
terraform import permitio_condition_set_rule.auditors_read_classified auditor,document:read,classified_documents,is_role
