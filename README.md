# Permit.io Terraform Provider

![tf-0.png](imgs/tf-0.png)

Permit.io is a cloud-based authorization service that allows you to define and manage permissions for your application.
In order to make it easier and safer to manage your objects and policies in Permit.io, we have created a Terraform provider.

The provider has 29 resource types and 8 data sources. With an environment-level API key, it
manages the policy of the key's environment (resources, action groups, roles, relations, role
derivations, condition sets and their rules, user attributes and proxy configs), its tenants,
users, groups, resource instances, relationship tuples, role assignments, Elements
configurations, the environment's email provider configuration and email templates. It also
manages projects, their environments, API keys and policy repositories; most of these operations
need a project-level or organization-level key, and each page says which key it needs. With a
project-level or organization-level key, the `project` and `environment` arguments name the
environment whose objects the provider manages. The
[docs index](https://registry.terraform.io/providers/permitio/permit-io/latest/docs) lists the
resource types and data sources by area.

## Documentation

- Use our public docs site for more info - https://docs.permit.io
- This Terraform provider has an auto-generated documentation site - https://registry.terraform.io/providers/permitio/permit-io/latest/docs
- Report security vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes.
- To verify a release you downloaded, follow [Verifying a release](SECURITY.md#verifying-a-release): it covers the GPG signature of `SHA256SUMS` and the `gh attestation verify` command for the release's zips.

## Upgrading from 0.0.x to 1.0

Read the [version 1 upgrade guide](docs/guides/version-1-upgrade.md), also on the
[Terraform Registry](https://registry.terraform.io/providers/permitio/permit-io/latest/docs/guides/version-1-upgrade),
before you change the version constraint to `~> 1.0`. Each change it lists says who is
affected, what to do, and what the plan shows, including any replacement.

## Upgrading from 1.0.x to 1.1.0

1.1.0 adds 12 resource types (`permitio_user`, `permitio_group`, `permitio_group_member`,
`permitio_group_nesting`, `permitio_relationship_tuple`, `permitio_resource_action_group`,
`permitio_role_derivation_conditions`, `permitio_elements_config`, `permitio_project`,
`permitio_environment`, `permitio_api_key` and `permitio_policy_repo`), the
`permitio_environment_api_key` data source, project-level and organization-level API keys,
Headers proxy authentication, and the `object` and `object_array` attribute types. It adds
`attributes` to roles and to the actions of `permitio_resource`, and `is_role` and
`is_resource` to `permitio_condition_set_rule`. A `~> 1.0`
constraint selects it. Read
[Upgrading from 1.0.x to 1.1.0](docs/guides/version-1-upgrade.md#upgrading-from-10x-to-110) in
the upgrade guide: it lists the 1.0.x known issues that 1.1.0 fixes, and the one change that
can fail a run that passes on 1.0.x.

## Upgrading from 1.1.x to 1.2.0

1.2.0 adds the `permitio_tenant_attribute`, `permitio_email_template` and
`permitio_email_configuration` resource types, and the `permitio_tenant_attribute` and
`permitio_email_template` data sources. It removes or renames nothing, and a `~> 1.1` constraint
selects it. Read
[Upgrading from 1.1.x to 1.2.0](docs/guides/version-1-upgrade.md#upgrading-from-11x-to-120) in
the upgrade guide: it asks you to check user set conditions written with the `subject.` prefix.

## Upgrading from 1.2.x to 1.3.0

1.3.0 adds the read-only `render_issue` attribute to `permitio_user_set`, `permitio_resource_set`
and the `permitio_condition_set` data source, and prints a warning for a set that Permit cannot
apply. It removes or renames nothing, and a `~> 1.2` constraint selects it. Read
[Upgrading from 1.2.x to 1.3.0](docs/guides/version-1-upgrade.md#upgrading-from-12x-to-130) in
the upgrade guide: it says what to do when the first plan prints that warning.

## Usage

The [examples directory](./examples) contains a number of examples of how to use the provider.
Each resource and data source has an example under `examples/resources/` or
`examples/data-sources/`, which its page in `docs/` shows. `examples/groups/` puts users in
groups with an environment-level key, and `examples/project-environments/` manages a project's
environments and API keys with a project-level key. The tests validate every example
under `examples/` with the provider built from this repository; the snippets below are not
validated, so the examples are the reference.

### Provider Definition

```hcl
terraform {
  required_providers {
    permitio = {
      source  = "permitio/permit-io"
      version = "~> 1.0"
    }
  }
}
```

### Configure the Provider

```hcl
# Set the API key in api_key or in the PERMITIO_API_KEY environment variable.
# With an environment-level key, the provider manages the key's environment. With
# a project-level or organization-level key, set environment, and with an
# organization-level key project too, to a key or ID (PERMITIO_ENVIRONMENT and
# PERMITIO_PROJECT). api_url (default https://api.permit.io) and timeout (seconds,
# default 10) can also be set with PERMITIO_API_URL and PERMITIO_TIMEOUT. A value
# set in this block takes precedence over its environment variable, so leave an
# argument out to use the environment variable.
provider "permitio" {}
```

### Creating Objects in Permitio

#### Create a Resource

```hcl
resource "permitio_resource" "document" {
  key         = "document"
  name        = "Document"
  description = "A confidential document"
  actions     = {
    "read" : {
      "name" : "Read",
      "description" : "Read a document",
    },
    "write" : {
      "name" : "Write",
      "description" : "Write a document",
    }
  }
  attributes = {}
}
```

#### Create a Role

```hcl
resource "permitio_role" "reader" {
  key         = "reader"
  name        = "Reader"
  description = "A role that allows reading documents"
  # Building the permission from the resource's key makes Terraform create the
  # resource before the role.
  permissions = [
    "${permitio_resource.document.key}:read"
  ]
  extends     = []
}
```

#### Create a User Attribute

```hcl
resource "permitio_user_attribute" "department" {
  key         = "department"
  description = "The department of the user"
  type        = "string"
}
```

#### Create a Tenant

```hcl
resource "permitio_tenant" "acme_corp" {
  key         = "acme-corp"
  name        = "Acme Corporation"
  description = "Main tenant for Acme Corporation"
  attributes  = jsonencode({
    region = "us-west"
    tier   = "enterprise"
  })
}
```

#### Create a Tenant Attribute

```hcl
resource "permitio_tenant_attribute" "tier" {
  key         = "tier"
  description = "The subscription tier of the tenant"
  type        = "string"
}
```

Tenant attributes are defined on the built-in `__tenant` resource and can be used in
ABAC condition sets.

## Requirements

To use the provider, one of:

- [Terraform](https://developer.hashicorp.com/terraform/install) 1.5.7 through 1.17. The
  offline tests, against a mock of the Permit API, run on 1.5.7 and 1.17.
- [OpenTofu](https://opentofu.org/docs/intro/install/) 1.11 through 1.13. The offline tests
  run on 1.11, 1.12 and 1.13.

To build the provider from source: [Go](https://go.dev/doc/install) 1.27 or later.

Each release is published for 13 platforms: `darwin_amd64`, `darwin_arm64`,
`freebsd_386`, `freebsd_amd64`, `freebsd_arm`, `freebsd_arm64`, `linux_386`,
`linux_amd64`, `linux_arm`, `linux_arm64`, `windows_386`, `windows_amd64` and
`windows_arm64`. The offline tests run on `linux_amd64` with each of those Terraform and
OpenTofu versions, and on `darwin_arm64` and `windows_amd64` with Terraform 1.17; the
other platforms are cross-compiled and not tested. On macOS the provider needs
macOS 13 (Ventura) or later, because it is built with Go 1.27.

## Building The Provider

1. Clone the repository
1. Enter the repository directory
1. Build the provider using the Go `install` command:

```shell
go install
```

## Adding Dependencies

This provider uses [Go modules](https://github.com/golang/go/wiki/Modules).
Please see the Go documentation for the most up to date information about using Go modules.

To add a new dependency `github.com/author/dependency` to your Terraform provider:

```shell
go get github.com/author/dependency
go mod tidy
```

Then commit the changes to `go.mod` and `go.sum`.

## Developing the Provider

[CONTRIBUTING.md](CONTRIBUTING.md) says how to set up a clone, run the tests and the hooks as CI
runs them, and cut a release.

If you wish to work on the provider, you'll first need [Go](http://www.golang.org) installed on your machine (see [Requirements](#requirements) above).

To compile the provider, run `go install`. This will build the provider and put the provider binary in the `$GOPATH/bin` directory.

To generate or update documentation, run `go generate`.

The unit tests and the offline tests need no API key: the offline tests run Terraform against a
fake Permit API. To run them:

```shell
GOTOOLCHAIN=auto go test -count=1 -skip '^TestAcc[A-Z]' ./...
```

To run the full test suite, acceptance tests included, set `PERMITIO_API_KEY` to the API key
of a Permit.io environment kept for testing and run `make testacc`; the acceptance tests fail
without it. The `TestAccProjectKey` tests also need `PERMITIO_PROJECT_API_KEY`, a project-level
admin key of a project kept for testing: they work in its first environment or create and delete
an environment, API keys or a policy repository there. The `TestAccOrgKey` tests need
`PERMITIO_ORG_API_KEY`, an organization-level key of an organization kept for testing: they
create and delete a project there.

_Note:_ Acceptance tests create and delete real objects in that Permit.io environment.

```shell
make testacc
```
