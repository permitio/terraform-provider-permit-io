# Import a proxy config by its key. The import reads the mapping rules in the
# order Permit holds them. If the configuration lists them in another order, the
# next apply sends them in the configuration's order. The import reads the secret
# only with an API key that may update the proxy config: the API masks it for any
# other key, so the import leaves auth_secret out of the state, and the next apply
# sends the secret in the configuration.
terraform import permitio_proxy_config.example billing
