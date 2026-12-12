# Import a user by its key. A user that already exists in Permit, such as one an
# application synced, is imported rather than created: creating it fails.
terraform import permitio_user.deploy_bot deploy-bot@example.com
