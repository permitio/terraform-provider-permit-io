# Import a policy repository using the format: project:repository. Each part is a
# key or an ID. The import leaves the private key out of the state until the next
# apply, which sets it from the configuration without replacing the repository.
terraform import permitio_policy_repo.policies billing:policies
