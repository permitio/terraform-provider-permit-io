# Claude Code Project Context

## Project
Terraform provider for Permit.io - manages Permit.io resources (resources, roles, relations, condition sets, proxy configs, etc.) via Terraform.

## Build & Test
```bash
GOTOOLCHAIN=auto go build ./...                    # Build
GOTOOLCHAIN=auto go test -count=1 -skip '^TestAcc' ./...  # Unit and offline tests (mock Permit API, no key needed)
PERMITIO_API_KEY=<key> GOTOOLCHAIN=auto TF_ACC=1 go test ./internal/provider/ -run <TestName> -v -timeout 300s  # Acceptance tests
prek install && prek run --all-files  # Hooks, as the CI prek job runs them (prek >= 0.5.4)
GOTOOLCHAIN=auto go build -o /tmp/vulnscan ./internal/acctest/vulnscan && GOTOOLCHAIN=auto /tmp/vulnscan -mode source -accept .github/vulnscan-accept.txt ./...  # Vulnerability scan, as CI runs it
GOTOOLCHAIN=auto go generate ./...                 # Docs and example formatting (needs terraform on PATH); CI fails on any change
GOTOOLCHAIN=auto go build -o /tmp/apicoverage ./internal/acctest/apicoverage && /tmp/apicoverage  # API coverage check against the vendored spec, as CI runs it (exit 0 pass, 1 findings, 2 did not run); to update the spec, curl -fsSo coverage/openapi.json https://api.permit.io/v2/openapi.json, run /tmp/apicoverage -update-lock (it rewrites the file without descriptions, summaries, titles and examples, and pins it) and triage the new operations in coverage/operations.yaml
GOTOOLCHAIN=auto go build -o /tmp/mutationgate ./internal/acctest/mutationgate && TF_ACC_TERRAFORM_PATH=<terraform> /tmp/mutationgate -gremlins <gremlins> -base origin/main  # Mutation tests on changed lines (gremlins at the version in mutation.yml; exit 0 pass, 1 efficacy below -threshold 90, 2 did not run); defaults bound it: 2 workers and go test -p 2, -timeout-coefficient 5 (max 5), each test process at most -cap 5m and -memory-mib 4096 (RLIMIT_AS on Linux, footprint polling on macOS); locally pass a -memory-mib below any memory watchdog
```
- Tool versions: golangci-lint, actionlint, zizmor and shellcheck in `.pre-commit-config.yaml` (Dependabot updates the SHAs and `# frozen:` tags), tfplugindocs and govulncheck in go.mod's `tool` directive (vulnscan runs it as `go tool govulncheck`, so go.mod is its only pin), GoReleaser in `.tool-versions` with its linux x86_64 checksum in `.github/scripts/install-goreleaser.sh` (change both together; CI installs it only through that script).
- Declared versions are the tested ones: Terraform from the offline job's floor leg (1.5.7) through the line of `TERRAFORM_VERSION` (1.17), OpenTofu from the line of its lowest leg through that of its highest (1.11 through 1.13). When the legs change, change the README, `templates/index.md.tmpl`, the upgrade guide's C1 and C2 (headings and anchors) and the migration skill's SKILL.md and references/changes.md, and the floors in its `scripts/scan.py` and `skills/tests/` to match, then run `go generate`. The prek job fails when one of those files leaves out either range, or declares a range, a floor ("below", "older than"), a ceiling ("above", "newer than"), a list of tested versions ("run on") or a `required_version` floor that the legs don't give, or any open range such as "Terraform 1.7 or later"; to say when Terraform or OpenTofu added a feature, write "Terraform added X in 1.7".
- `vulnscan` fails on every vulnerability govulncheck reports, called or not, unless `.github/vulnscan-accept.txt` lists it: one line with its ID, the scan mode (source or binary) and the reason. Accepted ones are still printed, called code cannot be accepted, and an entry that a complete scan no longer reports fails. Exit codes: 0 pass, 1 findings, 2 the scan did not complete.
- The only zizmor ignore in `.github/zizmor.yml` is the self-repository rule for release.yml: it calls test.yml as `./.github/workflows/test.yml` because actionlint rejects the `$/` syntax zizmor asks for.
- CI in test.yml is the aggregate check: it fails unless every job in its `needs` succeeded, except that `dependency-review` may be skipped on a push or a manual run (a release's call included). Add a new job to `needs` (the prek job fails when one is missing) and change `EXPECTED_JOBS`. To add or remove a resource or data source, change the generate job's `MIN_DOCS` and `wantResourceCount`/`wantDataSourceCount` in `internal/provider/schema_golden_test.go`, regenerate the schema golden file, and to remove one lower apicoverage's `defaultMinimums`.
- The `dependency-review` job in test.yml fails a pull request that brings in a dependency version with a high or critical vulnerability. It runs on pull requests only.
- release.yml publishes on a `v*` tag: it calls test.yml, then builds, scans and checks the release. The publish job, the only one that reads the GPG signing secrets, runs in the `release` environment, which waits for a reviewer's approval and deploys only from `v*` tags. A called workflow's job cannot ask for more permissions than its caller grants, even when it will be skipped, so release.yml's `tests` job grants every permission a test.yml job asks for, `pull-requests: write` for dependency review included; the prek job fails when one is missing.

## Offline tests
- Offline provider tests run Terraform against `internal/acctest/mockpermit`, a fake Permit API. Set `TF_ACC_TERRAFORM_PATH=/path/to/terraform` or put `terraform` on `PATH`; otherwise terraform-plugin-testing downloads the latest Terraform release.
- `mockpermit.New(t, mockpermit.Tenants)` serves only the listed route sets and points the provider at the fake through `PERMITIO_API_URL`/`PERMITIO_API_KEY` with `t.Setenv`, so these tests cannot use `t.Parallel`. A request to a route the fake does not serve fails the test; add the route to the mock's route table. So does a path with an empty or dot segment, which usually means an empty key or ID.
- CI pipes `go test -json` into `internal/acctest/checkgotest`, which fails the run when a test skips or no test runs. An offline test must not call `t.Skip`.
- Name every test that needs the real API `TestAcc*`: the offline job skips those by name and fails on any other test that skips, including a `resource.Test` without `TF_ACC`.
- `TestConsumerFixtures` (`consumer_test.go`) runs `validate` with this build on `testdata/consumer/`: `valid/*.tf` must validate and declare every resource and data source, and each `invalid/<case>/` holds a `main.tf` that must fail and an `expect.txt` with text every error must contain. When a schema change adds a rule users can break, add a case and raise `minInvalidFixtures`. It runs the CLI in `TF_ACC_TERRAFORM_PATH` or `terraform` on `PATH` and fails when neither is set; it does not download one.
- `TestExamples` (`examples_test.go`) runs `validate` the same way in every `examples/` directory with a `.tf` file, and fails when the provider, a resource or a data source has no `examples/provider/provider.tf`, `examples/resources/<name>/resource.tf` or `examples/data-sources/<name>/data-source.tf` declaring it, which its doc page embeds. Each example declares `required_providers`, so it validates on its own. When you add an example directory, raise `minExampleDirs`.
- `TestSchemaDescriptions` fails when the provider, a resource, a data source or any attribute has no description; the docs show them.
- `TestProviderSchemaGolden` compares the provider schema, with each attribute's plan modifiers, validators and default, to `internal/provider/testdata/provider-schema.json`. After an intended schema change, run `go test ./internal/provider/ -run TestProviderSchemaGolden -update` and review the diff. On a pull request, CI's Build job runs `schemadiff` on the base branch's file and this one and lists each change as BREAKING or non-breaking in the job summary; it fails only when it cannot compare.

## Testing with real API
- Use `PERMITIO_API_KEY` env var (not `PERMIT_API_KEY`)
- Provider env var is `PERMITIO_API_KEY`
- Tests create real resources in the Permit.io environment - clean up after
- To test locally with terraform CLI, build the binary and use a `terraformrc` with `dev_overrides`

## Known patterns & pitfalls
- **Null vs empty map**: Terraform distinguishes between null (field omitted) and empty map (`= {}`). When an Optional field's API returns an empty map but the user didn't specify the field, the provider must return null to match the plan. See `newAttributesModelsFromSDKWithPlan` for the pattern.
- **Return after errors**: Always `return` after `response.Diagnostics.AddError()` in CRUD methods. If you don't, the code goes on to set state from a zero-value model, and because a zero-value `types.Set` has no element type, the framework adds a second, misleading "Value Conversion Error" naming `!!! MISSING TYPE !!!`.
- **Keys vs IDs in references**: Arguments that name another object work only with its **key**: the API accepts an ID too but returns keys for most of them, so an ID there does not match the state. Only these carry `common.KeyNotID`, which rejects UUID-shaped values at plan time: relation `subject_resource`/`object_resource`, every role derivation argument, `resource_instance.resource`, and `role`/`resource` on the assignment resources; `permitio_role`'s `resource` and `extends` do not. User, tenant, group and resource instance arguments have no validator, because those keys can be UUIDs; their descriptions say to use the key.
- **Resource-scoped roles**: List permissions as action keys or action-group keys of the role's `resource` (e.g. `"read"`, `"editors"`), not in the `"resource:action"` format. The `resource` field must reference an existing resource key.

## Code structure
- `internal/provider/` - All resource implementations
- Each resource type has: `resource.go` (schema + CRUD), `client.go` (API calls), `model.go` (data models)
- `internal/provider/common/` - Shared utilities
- `internal/acctest/` - Test and CI tools: `mockpermit` (the fake Permit API), `checkgotest` (the CI test result checker), `providerschema` (schema snapshots and the diff that labels breaking changes), `schemadiff` (CI's schema change report), `datasourcetest` (checks a data source's schema against its model), and `apicoverage`, `vulnscan` and `mutationgate` (the commands above)
- SDK: `github.com/permitio/permit-golang` v1.3.0
