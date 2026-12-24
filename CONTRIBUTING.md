# Contributing

This page says how to set up a clone of the Permit.io Terraform provider, run its tests and
checks as CI runs them, and cut a release. Report a vulnerability privately, as
[SECURITY.md](SECURITY.md) describes, not in an issue or pull request. Everyone who takes part
follows the [code of conduct](.github/CODE_OF_CONDUCT.md).

## Setup

- **Go**, at the `toolchain` version in `go.mod`. The commands below set `GOTOOLCHAIN=auto`, so a
  Go 1.21 or later on your `PATH` downloads and runs that toolchain.
- **Terraform** or **OpenTofu**, at a version that [README.md](README.md#requirements) lists. The
  offline tests run the CLI that `TF_ACC_TERRAFORM_PATH` names, or else `terraform` on your
  `PATH`. Without either, the tests that validate the examples and the consumer fixtures fail,
  and the other offline tests download the latest Terraform release. `go generate` runs
  `terraform fmt`, so it needs `terraform` on your `PATH`.
- **Python 3.9** or later, for the migration skill's tests. They use the standard library only.
- **[prek](https://prek.j178.dev)**, at least the `minimum_prek_version` in
  `.pre-commit-config.yaml`. Once per clone, run

  ```shell
  prek install
  ```

  so that the hooks run on every commit. prek installs the tools of the hooks that come from a
  repository, at the versions the config pins; the local hooks (`repo: local`) run tools from
  your `PATH`, such as Go. A local run gets CI's result only with `GH_TOKEN` set, for zizmor's
  online audits, and with CI's shellcheck on your `PATH`, which actionlint runs on the
  workflows' `run:` blocks: the comments in `.pre-commit-config.yaml` say more.

## Tests

The unit and offline tests need no Permit API key. The offline tests run Terraform against
`internal/acctest/mockpermit`, a fake Permit API; one of them downloads provider v0.0.27 from
the Terraform Registry to test the upgrade from it.

```shell
GOTOOLCHAIN=auto go test -count=1 -skip '^TestAcc[A-Z]' ./...
```

The skip pattern drops the acceptance tests, which are named `TestAcc` followed by an upper-case
letter. CI fails when any other test skips, so an offline test must not call `t.Skip`.

The migration skill's tests, as `.github/workflows/skill.yml` runs them:

```shell
python3 -W error -m unittest discover -s skills/tests -v
```

Every hook on every file, as CI's prek job runs them: the linters, formatters and spell check,
the vulnerability scan, and the unit and offline tests. The gitleaks hook scans only staged
changes, so it checks your commits once `prek install` has run; CI's secrets job scans every
commit of a pull request.

```shell
prek run --all-files
```

The doc pages in `docs/` are generated from the schema descriptions, `templates/` and
`examples/`. After you change any of them, regenerate the pages and commit the result; CI fails
when `go generate` changes a file.

```shell
GOTOOLCHAIN=auto go generate ./...
```

The Build & Test section of [CLAUDE.md](CLAUDE.md) lists the other checks that CI runs, such as
the API coverage check and the mutation tests on changed lines, with the commands to run them
locally.

### Acceptance tests

The acceptance tests run against the real Permit API and create and delete objects in the
Permit.io environment of the API key: use an environment kept for testing. They fail at once
without a key.

```shell
PERMITIO_API_KEY=<key> GOTOOLCHAIN=auto TF_ACC=1 \
  go test ./internal/provider/ -run <TestName> -v -timeout 300s
```

`make testacc` runs every test with `TF_ACC=1`, the acceptance tests included.

The `TestAccProjectKey` tests configure the provider with a project-level key, which they read
from `PERMITIO_PROJECT_API_KEY`, and work in the first environment of its project or create and
delete an environment, API keys or a policy repository there; the repository's URL does not
resolve, so Permit never makes it the project's active one. The key must have the admin access
level, which creating an API key needs. The `TestAccOrgKey` tests configure the provider with an
organization-level key, which they read from `PERMITIO_ORG_API_KEY`, and create and delete a
project in its organization. Each fails without its key. CI's acceptance job leaves both out with
`-skip '^TestAcc(ProjectKey|OrgKey)'` and runs the `TestAccProjectKey` tests in a step of their
own. CI has no organization-level key, which could create and delete every project, so the
`TestAccOrgKey` tests run only by hand.

CI runs the acceptance tests on pushes to `main`, on pull requests from branches of this
repository, and in a release, on the pinned Terraform version. Each run creates its own
environment, named `tf-acc-<run ID>-<run attempt>-test`, in the project of the organization
secret `PERMITIO_SDK_CI_PROJECT_API_KEY`, which must be a project-level key shared with this
repository; the run's steps read it as `PERMITIO_PROJECT_API_KEY`. The run then runs the tests with
that environment's key, and deletes the environment in its last step, even when a test fails or
the run is cancelled (`internal/acctest/scratchenv`). `TestAccProjectKeyEnvironment` creates one
more environment in that project, `tf-acc-<run ID>-<run attempt>-test-env`
(`TF_ACC_NEW_ENVIRONMENT_KEY`; a random `tfacc-` key outside CI), and the step before the last
deletes it the same way when the test did not.
An environment the run could not delete is in the next section.
Pull requests from forks and from Dependabot get no key, so the acceptance job skips the tests; a
maintainer can run them with **Run workflow** on a branch of this repository.

### Leftover scratch environments

The delete step deletes the run's environment by ID, or by key when the ID finds none, sends a
request again on no answer, 408, 429 or 5xx for about three minutes, and checks that a GET by ID
and by key both answer 404. When the environment may still exist, the step fails with a warning
that says what the API answered and a line in the job summary; the job goes on.

`scratch-env-sweep.yml` runs every day. It lists the environments of the project whose key has
the forms above (`^tf-acc-[0-9]+(-[a-z0-9]+)+$`, the older `tf-acc-<run ID>-<run attempt>`
included) and that are older than 6 hours, which no run can still be using. It touches no other
environment. By default it only lists them in its job summary; it deletes them on a **Run
workflow** with `delete` ticked, and on every scheduled run once the repository variable
`SCRATCH_ENV_SWEEP` is `delete`. A scheduled run that finds a leftover or does not pass, and every
manual run, posts the counts to Slack (`PERMITIO_RND_SLACK_WEBHOOK_URL`).

What to do:

- **Found, none deleted**: read the job summary. If the environments there are leftovers, run the
  workflow with `delete` ticked, or set `SCRATCH_ENV_SWEEP` to `delete` so the daily run deletes
  them.
- **Deleted**: nothing. If it happens every day, look at the warnings of the acceptance job's
  delete step for why the runs leave environments behind.
- **Could not all be deleted**: the job summary names each one with what the API answered. Run
  the workflow again; an environment that stays needs deleting in the Permit app.
- **Did not complete**: read the run's log. The organization secret
  `PERMITIO_SDK_CI_PROJECT_API_KEY` must be shared with this repository and be a project-level
  key of the CI project.

## Pull requests

- On a pull request, the `CI` check in `.github/workflows/test.yml` passes only when the checks in
  `.github/workflows/checks.yml` all pass.
- After an intended change to the provider schema, update its snapshot with
  `GOTOOLCHAIN=auto go test ./internal/provider/ -run TestProviderSchemaGolden -update`, review
  the diff, and run `go generate`. The Build job lists each schema change in its summary, and fails
  on a breaking one unless the pull request has the `breaking-change` label. It reads the labels
  of the event that started the run: after adding the label, push again, or close and reopen the
  pull request.

## Slack messages

The workflows post to Slack with the action `permitio/actions/slack-notify`, which words each
message and decides whether there is something to post. The step's `message` says which kind it
is, and its `config` holds the titles and texts and names the reports and job outputs that it
reads. [The action's README](https://github.com/permitio/actions/blob/main/slack-notify/README.md)
lists the kinds and their settings.

To change a text, change `config` in the workflow. The findings, counts and states come from a
report or a job output, so change those in what writes them: `internal/acctest/vulnscan` for the
vulnerabilities, or a step or script of the job. The tests in `internal/acctest/workflowfacts`
check that each `config` is JSON and that the jobs, steps, outputs, files and pages it names
exist.

To try a message without posting it, add `dry-run: true` to the step's inputs on a branch, and
start the workflow there by hand:

```shell
gh workflow run coverage.yml --ref <branch>
```

The step fails when Slack would not take the message, and its output `payload` is the message as
JSON, which a next step can print. Don't print that of security.yml: it holds every finding, and
the logs are public. Remove `dry-run` before the merge; the tests fail on it.

The last step of each `notify` job posts with curl when the action did not start. Keep its bash the
same in every workflow: the tests compare the copies and run each.

## Releases

A maintainer releases from `main`:

1. Write the release notes. GoReleaser writes none (`changelog.disable` in `.goreleaser.yml`).
2. Run the provider harness on the commit to release, and go on only when all of it passes. The
   harness is a Permit-internal suite that runs the build against a real Permit backend: the
   lifecycle of every resource type, each API key level, and the upgrade from 0.0.27 and from
   the previous release. Contributors outside Permit can't run it; a maintainer does.
3. Tag a commit of `main` with the version, such as `v1.2.3`, or `v1.2.3-rc.1` for a
   prerelease, and push the tag:

   ```shell
   git tag v1.2.3 <commit>
   git push origin v1.2.3
   ```

   Only a tag that starts with `v` and a digit (`v[0-9]*`) starts the release workflow.

4. `.github/workflows/release.yml` checks that the tag is a version on a commit of `main`, runs
   every test in `checks.yml`, the acceptance tests included, builds the release, scans its
   binaries for vulnerabilities and checks its files.
5. The Publish job runs in the `release` environment, which waits for a member of the R&D team to
   approve it (**Review deployments** on the run). It then builds the release again, signs its
   checksums, uploads it as a draft, and publishes the draft only when its files match the build
   that was scanned. A prerelease tag makes a GitHub prerelease.
6. Add the release notes to the published release:

   ```shell
   gh release edit v1.2.3 --notes-file <notes.md>
   ```
