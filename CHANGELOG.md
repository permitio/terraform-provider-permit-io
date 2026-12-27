# Changelog

The release notes for each version are on the
[GitHub releases page](https://github.com/permitio/terraform-provider-permit-io/releases).

To upgrade from a 0.x version to 1.0, follow the
[version 1 upgrade guide](docs/guides/version-1-upgrade.md). To upgrade from 1.0.x to 1.1.0, read
its section
[Upgrading from 1.0.x to 1.1.0](docs/guides/version-1-upgrade.md#upgrading-from-10x-to-110). To
upgrade from 1.1.x to 1.2.0, read its section
[Upgrading from 1.1.x to 1.2.0](docs/guides/version-1-upgrade.md#upgrading-from-11x-to-120). To
upgrade from 1.2.x to 1.3.0, read its section
[Upgrading from 1.2.x to 1.3.0](docs/guides/version-1-upgrade.md#upgrading-from-12x-to-130). To
upgrade from 1.3.x to 1.4.0, read its section
[Upgrading from 1.3.x to 1.4.0](docs/guides/version-1-upgrade.md#upgrading-from-13x-to-140).

## 1.4.0

1.4.0 adds the `type_attributes` argument to `permitio_resource`. Nothing in it is a breaking
change: a configuration that plans no change on 1.3.x plans none on 1.4.0. The provider still has
29 resource types and 8 data sources.

### Type attributes of a resource

`type_attributes` holds key and value pairs of the resource type itself, such as the team that owns
it, and the Permit API can filter resources by them. `attributes` is something else: it defines the
typed attributes that each object of the type has.

```terraform
resource "permitio_resource" "document" {
  key             = "document"
  name            = "Document"
  actions         = { read = { name = "Read" } }
  type_attributes = jsonencode({ team = "docs", tier = "internal" })
}
```

It works as `attributes` does on `permitio_role` and on the actions of `permitio_resource`:

- It is a JSON object, whose values can be nested. Differences in whitespace and key order do not
  show as changes.
- Leaving the argument out, or removing it, keeps the type attributes the resource has in Permit,
  including ones set outside Terraform. The state shows them, and the plan is empty.
- `type_attributes = jsonencode({})` clears them.

The `permitio_resource` data source returns `type_attributes` too.

### Upgrading from 1.3.x

A `~> 1.3` constraint selects 1.4.0 on the next `terraform init -upgrade`. A configuration that
uses `type_attributes` should require it with `version = "~> 1.4"`, so that `terraform init` fails
on a lock file that still selects 1.3.x. Read
[Upgrading from 1.3.x to 1.4.0](docs/guides/version-1-upgrade.md#upgrading-from-13x-to-140) in
the version 1 upgrade guide for resources that already have type attributes in Permit.

## 1.3.0

1.3.0 shows when and why Permit cannot apply a user set or a resource set: as a warning, and in
the new read-only `render_issue` attribute. Nothing in it is a breaking change: a configuration
that plans no change on 1.2.x plans none on 1.3.0. The provider still has 29 resource types and 8
data sources.

### Condition sets that Permit cannot apply

Permit can store a user set or a resource set and then find that it cannot generate a policy from
its conditions. PDPs then keep the policy they last received for the set, if any, and changes to
the set do not take effect. `permitio_user_set`, `permitio_resource_set` and the
`permitio_condition_set` data source now show this:

- `terraform plan` and `terraform apply` print a warning that names the set and says what is
  wrong. The run does not fail.
- The read-only `render_issue` attribute holds a `code`, a `message` and a `since` time. It is
  null when Permit knows of no issue.

Permit checks a set shortly after a change, and the provider does not wait for that check. An
apply that creates a set with an issue therefore usually prints no warning, and the next plan
does. In the same way, the apply that fixes a set can still print the old warning, and the next
plan shows whether the issue is gone.

### Changes

- A change to the `permissions` of a `permitio_role` now fails the apply when the answer has a
  success status but is not a role, such as a proxy's page. 1.2.0 ignored that answer.
- Some errors with a long answer from the Permit API showed only the HTTP status. They now show
  the API's message too.
- The `permitio_role` documentation says that an environment can already have the top-level roles
  `admin`, `editor` and `viewer`. Creating a role that already exists in Permit fails: import it
  instead.

### Upgrading from 1.2.x

A `~> 1.2` constraint selects 1.3.0 on the next `terraform init -upgrade`. A configuration that
reads `render_issue` should require it with `version = "~> 1.3"`, so that `terraform init` fails
on a lock file that still selects 1.2.x.

The first plan on 1.3.0 can print a warning for a set that Permit could not apply before the
upgrade either. Read
[Upgrading from 1.2.x to 1.3.0](docs/guides/version-1-upgrade.md#upgrading-from-12x-to-130) in
the version 1 upgrade guide for what to do.

### Compatibility

Terraform 1.5.7 through 1.17 and OpenTofu 1.11 through 1.13, on the platforms 1.2.0 supports.
Tested offline against a mock of the Permit API and in CI against the Permit API.

**Full changes**:
https://github.com/permitio/terraform-provider-permit-io/compare/v1.2.0...v1.3.0

## 1.2.0

1.2.0 adds three resource types and two data sources, and builds the provider on permit-golang
v2. Nothing in it is a breaking change: a configuration that plans no change on 1.1.x plans none
on 1.2.0. The provider now has 29 resource types and 8 data sources.

### New resource types and data sources

| Type | What it manages |
|---|---|
| `permitio_tenant_attribute` | A typed attribute on tenants, for use in ABAC conditions |
| `permitio_email_template` | The email Permit sends for one template type of an environment |
| `permitio_email_configuration` | The SMTP or Mailgun server Permit sends email through for an environment |
| data source `permitio_tenant_attribute` | A tenant attribute, by key |
| data source `permitio_email_template` | An email template, by template type |

The API has no delete for an email template or an email configuration, so `terraform destroy`
removes either one from the state and leaves it in Permit. Permit returns the SMTP password and the
Mailgun API key masked, so the state keeps the value last applied, and a change made to it outside
Terraform is not detected.

Permit sanitizes an email template when it stores it: it escapes HTML characters in the `subject`
and removes tags such as `html`, `head` and `body` from the `messages`. When Permit stores a value
in another form, the apply fails and names the subject or message that changed, so write the value
as Permit stores it.

### Changes

- The provider calls the Permit API through permit-golang v2. Arguments and attributes keep their
  names and types, and an empty `description` on a tenant or a relation is kept through create,
  update and import.
- The user set documentation names user attributes with the `user.` prefix, such as `user.email`.
  `subject.` is an older spelling of it: Permit stores a condition written with it but leaves it
  out of the policy.

### Upgrading from 1.1.x

A `~> 1.1` constraint selects 1.2.0 on the next `terraform init -upgrade`. A configuration that
uses something new in 1.2.0 should require it with `version = "~> 1.2"`, so that `terraform init`
fails on a lock file that still selects 1.1.x.

Check the `conditions` of your `permitio_user_set` and `permitio_resource_set` for keys written
with the `subject.` prefix, such as `subject.email`, and rename them to `user.` and `resource.`.
Read [Upgrading from 1.1.x to 1.2.0](docs/guides/version-1-upgrade.md#upgrading-from-11x-to-120)
in the version 1 upgrade guide for the details.

### Compatibility

Terraform 1.5.7 through 1.17 and OpenTofu 1.11 through 1.13, on the platforms 1.1.0 supports.
Tested offline against a mock of the Permit API, in CI against the Permit API, and end to end
against a local Permit backend on Terraform 1.17.2, Terraform 1.5.7 and OpenTofu 1.13.11.

**Full changes**:
https://github.com/permitio/terraform-provider-permit-io/compare/v1.1.0...v1.2.0
