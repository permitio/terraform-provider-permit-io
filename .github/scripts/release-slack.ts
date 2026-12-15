// Posts a release's outcome to the R&D channel: the notify job of
// .github/workflows/release.yml runs `node .github/scripts/release-slack.ts` once every
// other job has ended, whatever their results, and posts through slack.ts.
// - When every job passed, the release is published and verified, and the announcement
//   gives the version, the release's link, the Terraform Registry link, and whether it is
//   the Latest release or a pre-release.
// - When the Publish job passed but a later one did not, the release is out but its checks
//   did not all pass: the alert says so and marks each job that did not pass with :x:.
// - Otherwise the release failed, and the alert names the version, links the run, and
//   marks each job that failed, was cancelled or did not run with :x:.
//
// Input, through the environment:
// - PERMITIO_RND_SLACK_WEBHOOK_URL: the R&D channel's incoming webhook,
//   https://hooks.slack.com/services/... When it is not set, slack.ts's runStep fails the
//   step on the upstream repository, and skips the post with a notice on a fork.
// - TAG_RESULT, TESTS_RESULT, BUILD_RESULT, SCAN_RESULT, ARTIFACTS_RESULT, ATTEST_RESULT,
//   PUBLISH_RESULT and VERIFY_RESULT: the result of each job before this one.
// - RELEASE_TAG: the pushed tag, such as v1.2.3 or v1.2.3-rc.1.
// - LATEST_TAG: the tag of the repository's Latest release; empty when it could not be read.
// - GITHUB_SERVER_URL, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_SHA, GITHUB_REF_NAME and
//   GITHUB_EVENT_NAME come from the runner.
//
// Exit codes: 0 posted, or no webhook on a fork (a notice); 1 Slack did not take the
// message, PERMITIO_RND_SLACK_WEBHOOK_URL is not a Slack webhook, or it is not set on the upstream
// repository; 2 an input is missing or invalid. On 1 or 2 the workflow's next step posts
// that the release workflow failed, without this script. No job needs the notify job, so
// none of these can stop the release.

import {
  codeSpan,
  contextBlock,
  ended,
  type Env,
  escapeMrkdwn,
  header,
  InputError,
  type Io,
  type JobResult,
  jobResult,
  type Message,
  processIo,
  required,
  type RunContext,
  runContext,
  runStep,
  section,
  type SlackPayload,
} from "./slack.ts";

export const SECRET_NAME = "PERMITIO_RND_SLACK_WEBHOOK_URL";
const PROVIDER = "terraform-provider-permit-io";
const REGISTRY = "https://registry.terraform.io/providers/permitio/permit-io";

// A release tag as release.yml's tag job accepts it: vX.Y.Z, then optionally a
// pre-release suffix such as -rc.1, which makes the release a GitHub pre-release.
const TAG = /^v(?<version>\d+\.\d+\.\d+(?<suffix>-[0-9A-Za-z.-]+)?)$/;

/** The jobs before notify in release.yml, in order, as the run's page names them. */
export const RELEASE_JOBS = [
  { variable: "TAG_RESULT", name: "Check the tag" },
  { variable: "TESTS_RESULT", name: "Tests" },
  { variable: "BUILD_RESULT", name: "Build" },
  { variable: "SCAN_RESULT", name: "Scan the binaries" },
  { variable: "ARTIFACTS_RESULT", name: "Check the release files" },
  { variable: "ATTEST_RESULT", name: "Attest the release files" },
  { variable: "PUBLISH_RESULT", name: "Publish" },
  { variable: "VERIFY_RESULT", name: "Verify the published release" },
] as const;

const PUBLISH = "Publish";
// The branch release.yml's tag job checks the tagged commit is on.
const RELEASE_BRANCH = "main";

export interface JobOutcome {
  readonly name: string;
  readonly result: JobResult;
}

export interface Release {
  readonly context: RunContext;
  readonly tag: string;
  /** The tag without its `v`: the version the Terraform Registry lists. */
  readonly version: string;
  readonly prerelease: boolean;
  /** Whether it is the repository's Latest release; null when that could not be read. */
  readonly latest: boolean | null;
  readonly url: string;
}

/** Which release it is: the Latest one, a pre-release, or one that is not Latest. */
function kind(release: Release): string {
  if (release.prerelease) {
    return "a pre-release";
  }
  if (release.latest === true) {
    return "the Latest release";
  }
  if (release.latest === null) {
    return "a release; whether it is Latest could not be read";
  }
  return "a release that is not marked Latest";
}

function jobLines(jobs: readonly JobOutcome[]): string {
  return jobs
    .map((job) =>
      job.result === "success"
        ? `:white_check_mark: ${job.name}`
        : `:x: ${job.name} ${ended(job.result)}`,
    )
    .join("\n");
}

function stoppedJobs(jobs: readonly JobOutcome[]): string {
  const stopped = jobs.flatMap((job) =>
    job.result === "failure" || job.result === "cancelled"
      ? [`${job.name} ${ended(job.result)}`]
      : [],
  );
  return stopped.length === 0 ? "No job ran" : stopped.join("; ");
}

/**
 * The alert for a release that was not published: a header naming the version, the jobs
 * that failed or were cancelled, and each job's result, :x: for every one that did not pass.
 */
export function buildFailurePayload(release: Release, jobs: readonly JobOutcome[]): SlackPayload {
  const version = escapeMrkdwn(release.version);
  const why = stoppedJobs(jobs);
  return {
    text: `:x: Release failed: ${PROVIDER} ${version}. ${why}.`,
    blocks: [
      header(`:x: Release failed: ${PROVIDER} ${release.version}`),
      section(`*${PROVIDER} ${version} was not published*: ${why}. The run's log says why.`),
      {
        type: "section",
        fields: [
          { type: "mrkdwn", text: `*Tag*\n${codeSpan(release.tag)}` },
          { type: "mrkdwn", text: `*Jobs*\n${jobLines(jobs)}` },
        ],
      },
      contextBlock(release.context),
    ],
    unfurl_links: false,
    unfurl_media: false,
  };
}

/**
 * The alert for a release that was published but whose later checks did not all pass:
 * the release is out, so whoever reads it checks the release before anyone uses it.
 */
export function buildUncheckedPayload(release: Release, jobs: readonly JobOutcome[]): SlackPayload {
  const version = escapeMrkdwn(release.version);
  const why = stoppedJobs(jobs);
  return {
    text:
      `:rotating_light: ${PROVIDER} ${version} was published, but its checks did not all ` +
      `pass: ${why}.`,
    blocks: [
      header(`:rotating_light: Published, but checks failed: ${PROVIDER} ${release.version}`),
      section(
        `*${PROVIDER} ${version} is published, but its checks did not all pass*: ${why}. ` +
          "Check the release before anyone uses it; the run's log says what failed.",
      ),
      {
        type: "section",
        fields: [
          { type: "mrkdwn", text: `*Release*\n<${release.url}|${version}>` },
          { type: "mrkdwn", text: `*Jobs*\n${jobLines(jobs)}` },
        ],
      },
      contextBlock(release.context),
    ],
    unfurl_links: false,
    unfurl_media: false,
  };
}

export function buildReleasePayload(release: Release): SlackPayload {
  const version = escapeMrkdwn(release.version);
  const registry = `${REGISTRY}/${release.version}`;
  const what = kind(release);
  return {
    text: `:rocket: ${PROVIDER} ${version} is published: ${what}.`,
    blocks: [
      section(`:rocket: *${PROVIDER} ${version} is published*: ${what}.`),
      {
        type: "section",
        fields: [
          { type: "mrkdwn", text: `*Release*\n<${release.url}|${version}>` },
          {
            type: "mrkdwn",
            text: `*Terraform Registry*\n<${registry}|permitio/permit-io ${version}>`,
          },
        ],
      },
      contextBlock(release.context),
    ],
    unfurl_links: false,
    unfurl_media: false,
  };
}

/**
 * The release the run is for. A tag that is not a release tag is an error only for the
 * announcement: the alert names it as it is, since the tag job fails on it. The run's ref
 * is the tag; once the tag job has checked the tagged commit, the message names the
 * branch that job checks it is on.
 */
export function readRelease(env: Env, announce: boolean): Release {
  const run = runContext(env);
  const checked = jobResult(env, "TAG_RESULT") === "success";
  const context = checked ? { ...run, branch: RELEASE_BRANCH } : run;
  const tag = required(env, "RELEASE_TAG");
  const match = TAG.exec(tag);
  const version = match?.groups?.["version"];
  if (version === undefined && announce) {
    throw new InputError(`RELEASE_TAG is "${tag}", not a release tag such as v1.2.3.`);
  }
  const latestTag = env["LATEST_TAG"] ?? "";
  return {
    context,
    tag,
    version: version ?? tag,
    prerelease: match?.groups?.["suffix"] !== undefined,
    latest: latestTag === "" ? null : latestTag === tag,
    url: `${context.repoUrl}/releases/tag/${encodeURIComponent(tag)}`,
  };
}

export function readJobs(env: Env): JobOutcome[] {
  return RELEASE_JOBS.map((job) => ({ name: job.name, result: jobResult(env, job.variable) }));
}

/**
 * The announcement when every job passed; the alert that the release was published but
 * not fully checked when Publish passed and a later job did not; the alert that the release
 * failed otherwise.
 */
export function buildMessage(env: Env): Message {
  const jobs = readJobs(env);
  const passed = jobs.every((job) => job.result === "success");
  const release = readRelease(env, passed);
  const common = {
    secretName: SECRET_NAME,
    notConfigured:
      `${SECRET_NAME} is not shared with this repository, so the release's outcome was not ` +
      "posted. Share the organization secret with this repository to post it.",
  };
  if (passed) {
    return { ...common, payload: buildReleasePayload(release), what: "the release announcement" };
  }
  if (jobs.some((job) => job.name === PUBLISH && job.result === "success")) {
    return {
      ...common,
      payload: buildUncheckedPayload(release, jobs),
      what: "that the release's checks failed",
    };
  }
  return {
    ...common,
    payload: buildFailurePayload(release, jobs),
    what: "that the release failed",
  };
}

/** Builds the announcement or the alert and posts it. Returns the exit code. */
export async function main(io: Io): Promise<number> {
  return runStep(io, async () => buildMessage(io.env));
}

if (import.meta.main) {
  process.exitCode = await main(processIo());
}
