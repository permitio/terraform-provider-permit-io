# Security policy

## Reporting a vulnerability

Report vulnerabilities in this provider privately, through GitHub's private vulnerability
reporting: open <https://github.com/permitio/terraform-provider-permit-io/security/advisories/new>,
or the repository's **Security** tab and choose **Report a vulnerability**. Please don't open a
public issue or pull request for a vulnerability.

Include the provider version, the resource or data source involved, what an attacker could do,
and the steps to reproduce it.

## Disclosure

The maintainers acknowledge the report within 7 days and follow up in it, and may ask you there
for more detail. When a reported vulnerability is confirmed, its fix ships in a new release of
the provider, and a GitHub security advisory for it is published with that release. The
maintainers release a fix, or publish an advisory, within 90 days of the report. Please keep
the vulnerability private until then.

## Scope

Reports about this repository's code, the release artifacts it publishes and its GitHub Actions
workflows are in scope. The Permit.io service and its API are not: report a security concern
about them as the [Permit.io Trust Center](https://www.permit.io/trust) describes.

## Supported versions

Security fixes go into the latest release only. To get them, upgrade to the latest release.

| Version | Security fixes |
|---------|----------------|
| 1.3.x | Yes, in the latest 1.3.x release |
| 1.2.x | No: upgrade to 1.3.x, which a `~> 1.2` constraint selects |
| 1.1.x | No: upgrade to 1.3.x, which a `~> 1.1` constraint selects |
| 1.0.x | No: upgrade to 1.3.x, which a `~> 1.0` constraint selects |
| 0.0.x | No: upgrade with the [version 1 upgrade guide](docs/guides/version-1-upgrade.md) |

## Verifying a release

The `SHA256SUMS` file of each release is signed with GPG. When `terraform init` or `tofu init`
installs the provider, it checks that signature against the keys that the Terraform Registry or
the OpenTofu Registry lists for the `permitio` namespace. Both registries list the two keys
below.

Since v0.0.26, releases are signed with this key:

```text
Permit.io Terraform Provider <support@permit.io>
0EB5 DFC6 BE9C F8F6 194D  60C1 F202 32E8 EB0B CD67
```

Releases up to v0.0.25 are signed with the key
`2B15 774F 2440 B7C8 D20C  8EF6 CC8A 88C4 80E1 7D9B`, which both registries also list for the
namespace.

To check a release you downloaded from GitHub, such as 1.0.1 for `linux_amd64`:

```shell
VERSION=1.0.1
NAME=terraform-provider-permit-io_$VERSION
BASE=https://github.com/permitio/terraform-provider-permit-io/releases/download/v$VERSION
curl -fsSLO "$BASE/${NAME}_SHA256SUMS"
curl -fsSLO "$BASE/${NAME}_SHA256SUMS.sig"
curl -fsSLO "$BASE/${NAME}_linux_amd64.zip"

# Import the keys that the Terraform Registry lists for the permitio namespace.
curl -fsSL 'https://registry.terraform.io/v2/gpg-keys?filter%5Bnamespace%5D=permitio' |
  jq -r '.data[].attributes["ascii-armor"]' | gpg --import

gpg --verify "${NAME}_SHA256SUMS.sig" "${NAME}_SHA256SUMS"
sha256sum --ignore-missing -c "${NAME}_SHA256SUMS"     # Linux
shasum -a 256 --ignore-missing -c "${NAME}_SHA256SUMS" # macOS
```

`gpg --verify` must print `Good signature` and the fingerprint above, which it may print without
the spaces. It also warns that the key is not certified with a trusted signature, which only means
that you have not certified the key yourself. The checksum command must print `OK` for the zip.

Since v1.0.0, each release's zips and manifest also have GitHub artifact attestations: build
provenance and an SBOM. To check a file with the [GitHub CLI](https://cli.github.com):

```shell
gh attestation verify "${NAME}_linux_amd64.zip" --repo permitio/terraform-provider-permit-io
```
