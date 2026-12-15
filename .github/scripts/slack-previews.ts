// Shows how every Slack message looks: `node .github/scripts/slack-previews.ts` runs each
// Slack script over each of its cases, the way a workflow step runs it, and writes what
// it posts to testdata/slack-previews/<message>--<case>.json as
// {message, case, channel, when, payload}. `payload` is null when the script posts
// nothing. It deletes the files of cases that no longer exist, and prints a Slack Block
// Kit Builder link for each message, to see it rendered.
//
// slack-format.test.ts checks that each file is what this script writes today, so a
// change to a message shows as a diff of these files. A new Slack script needs one entry
// in MESSAGES: its main(), the channel it posts to, and its cases. A `fallback` case
// shows what a notify job's last step, in bash, posts in place of its script's message;
// run-failed-step.ts runs that step from the workflow.

import { mkdtemp, readdir, rm, unlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { main as apiDriftMain } from "./api-drift-slack.ts";
import { main as sweepMain } from "./scratch-env-sweep-slack.ts";
import { main as releaseMain } from "./release-slack.ts";
import { runFailedStep } from "./run-failed-step.ts";
import { main as securityMain } from "./security-slack.ts";
import { type Io, type SlackPayload, validatePayload } from "./slack.ts";
import { posted, recordingIo, RUNNER_ENV, WEBHOOK } from "./slack-testing.ts";

const TESTDATA = join(import.meta.dirname, "testdata");
export const PREVIEWS_DIR = join(TESTDATA, "slack-previews");
const BLOCK_KIT_BUILDER = "https://app.slack.com/block-kit-builder#";

/** The channels the webhooks post to: R&D (PERMITIO_RND_SLACK_WEBHOOK_URL) and security. */
export type Channel = "rnd" | "security";

type CaseEnv = Readonly<Record<string, string | undefined>>;

export interface PreviewCase {
  readonly case: string;
  /** One plain sentence: when the script posts this. */
  readonly when: string;
  /** The step's environment on top of the message's; undefined leaves a variable unset. */
  readonly env?: CaseEnv;
  /** Files the script reads: the variable that names each one, and what it holds. */
  readonly files?: Readonly<Record<string, string>>;
  /** What Slack answers the post; it takes it when this is not set. */
  readonly slackAnswer?: SlackAnswer;
  /** What posts it, when that is not the message's script. */
  readonly main?: (io: Io) => Promise<number>;
}

export interface SlackAnswer {
  readonly status: number;
  readonly body: string;
}

export interface PreviewMessage {
  readonly message: string;
  readonly channel: Channel;
  /** The secret that holds the channel's webhook. */
  readonly secretName: string;
  readonly main: (io: Io) => Promise<number>;
  /** The environment every case starts from, on top of the runner's. */
  readonly env: CaseEnv;
  readonly cases: readonly PreviewCase[];
}

export interface Preview {
  readonly message: string;
  readonly case: string;
  readonly channel: Channel;
  readonly when: string;
  /** What the script posts; null when it posts nothing. */
  readonly payload: SlackPayload | null;
  /** For a case where Slack refuses the post: Slack's answer, and what the step logs. */
  readonly slackAnswer?: SlackAnswer;
  readonly log?: readonly string[];
}

// ---------------------------------------------------------------------------
// Inputs

// Text a message must show as written: it must not ping, link, format or break a line.
const SPECIAL =
  "<!channel> @here & *bold* _it_ ~s~ `code` |pipe| <https://evil.example|click> " +
  "‮rtl​\nnext line \u{1F680}";
// SPECIAL on one line, as each line of TruffleHog's locations file is.
const ONE_LINE = SPECIAL.replaceAll("\n", " ");
const LONG_BRANCH = `feature/${"a-very-long-branch-name-".repeat(9)}${SPECIAL}`;

const SECURITY_TESTDATA = join(TESTDATA, "security-slack");
const SOURCE_CLEAN = join(SECURITY_TESTDATA, "source-clean.json");
const SOURCE_ACCEPTED = join(SECURITY_TESTDATA, "source-accepted.json");
const RELEASE_TO_FIX = join(SECURITY_TESTDATA, "release-to-fix.json");
const ABSENT = join(TESTDATA, "slack-previews-absent.json");
const NO_ALERTS = "[]";

const SEVERITY_CYCLE = ["critical", "high", "high", "medium", "low"] as const;

/** A govulncheck report as `vulnscan -json` writes it, with `count` hostile findings. */
function worstCaseReport(count: number): string {
  const vulns = Array.from({ length: count }, (_, index) => ({
    id: index % 3 === 0 ? `GO-2026-${String(index + 1).padStart(4, "0")}` : `${SPECIAL}${index}`,
    module: `example.com/${SPECIAL}`,
    version: "v0.0.1",
    fixed: index % 2 === 0 ? "" : "v0.0.2",
    summary: `${SPECIAL} `.repeat(20),
    level: "called",
  }));
  return JSON.stringify({
    mode: "binary",
    result: "did-not-complete",
    exit_code: 2,
    scans_complete: 12,
    scans_total: 13,
    to_fix: vulns,
    accepted: vulns.map((vuln) => Object.assign({}, vuln, { reason: `${SPECIAL} `.repeat(10) })),
    stale: [SPECIAL, "GO-2020-0001"],
    problems: [`${SPECIAL} `.repeat(30)],
    unlisted: false,
  });
}

/** An alert list as the notify job's alert steps write it, with `count` hostile alerts. */
function worstCaseAlerts(count: number): string {
  return JSON.stringify(
    Array.from({ length: count }, (_, index) => ({
      severity: SEVERITY_CYCLE[index % SEVERITY_CYCLE.length],
      subject: `${SPECIAL}${index}`,
      source: SPECIAL,
      url: `https://evil.example/${index}`,
      summary: `${SPECIAL} `.repeat(10),
    })),
  );
}

const SOME_ALERTS = JSON.stringify([
  {
    severity: "high",
    subject: "golang.org/x/net",
    source: "GHSA-4v7x-pqxf-cx7m",
    url: "https://github.com/permitio/terraform-provider-permit-io/security/dependabot/12",
    summary: "HTTP/2 rapid reset can cause excessive work in net/http",
  },
  {
    severity: "medium",
    subject: "golang.org/x/crypto",
    source: "GHSA-v778-237x-gjrc",
    url: "https://github.com/permitio/terraform-provider-permit-io/security/dependabot/13",
    summary: "Misuse of ServerConfig.PublicKeyCallback may cause authorization bypass",
  },
]);

const RELEASE_JOBS_PASSED = {
  TAG_RESULT: "success",
  TESTS_RESULT: "success",
  BUILD_RESULT: "success",
  SCAN_RESULT: "success",
  ARTIFACTS_RESULT: "success",
  ATTEST_RESULT: "success",
  PUBLISH_RESULT: "success",
  VERIFY_RESULT: "success",
};

const NOT_ALL_DELETED = {
  SWEEP_RESULT: "failure",
  SWEEP_EXIT: "1",
  FOUND: "3",
  DELETED: "2",
  FAILED: "1",
  MODE: "delete",
};
const NO_SWEEP_COUNTS = { SWEEP_EXIT: "", FOUND: "", DELETED: "", FAILED: "" };
// The sweep's one untrusted text is the branch, which the message cuts at 100 characters,
// so the special characters come first.
const HOSTILE_BRANCH = `${SPECIAL}\nnext line ${"a-very-long-branch-name-".repeat(9)}`;

export const MESSAGES: readonly PreviewMessage[] = [
  {
    message: "security",
    channel: "security",
    secretName: "PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
    main: securityMain,
    env: {
      GITHUB_EVENT_NAME: "schedule",
      SLACK_NOTICE: "scan",
      REPORTS_DOWNLOAD: "success",
      SOURCE_RESULT: "success",
      SOURCE_REPORT: SOURCE_CLEAN,
      RELEASE_RESULT: "success",
      RELEASE_REPORT: SOURCE_CLEAN,
      RELEASE_TAG: "v1.0.4",
      SIGNATURE_RESULT: "success",
      SIGNATURE: "0",
      GITLEAKS_RESULT: "success",
      GITLEAKS_FINDINGS: "0",
      TRUFFLEHOG_RESULT: "success",
      TRUFFLEHOG_VERIFIED: "0",
      TRUFFLEHOG_LOCATIONS_POST: "",
      DEPENDABOT_OPEN: "1",
      DEPENDABOT_OLDEST_DAYS: "2",
    },
    cases: [
      {
        case: "alert",
        when:
          "The scan finds a vulnerability to fix in the latest release and a HIGH " +
          "Dependabot alert.",
        env: { RELEASE_REPORT: RELEASE_TO_FIX, DEPENDABOT_OPEN: "3", DEPENDABOT_OLDEST_DAYS: "9" },
        files: { DEPENDABOT_ALERTS: SOME_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "post-refused",
        when:
          "Slack refuses the alert, here because the webhook was removed, so the step fails " +
          "and the run shows red.",
        env: { RELEASE_REPORT: RELEASE_TO_FIX },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
        slackAnswer: { status: 404, body: "no_service" },
      },
      {
        case: "notice",
        when:
          "The scan finds only vulnerabilities the accept file accepts, alerts below HIGH, or " +
          "gitleaks findings to review.",
        env: { SOURCE_REPORT: SOURCE_ACCEPTED, GITLEAKS_FINDINGS: "2" },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "nothing-found",
        when: "Every part of the run ran and found nothing, so nothing is posted.",
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "signature-not-verified",
        when: "The latest release's checksums are not signed by the release key.",
        env: { SIGNATURE_RESULT: "failure", SIGNATURE: "1" },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "verified-secret",
        when:
          "TruffleHog verifies a secret in the history; where it is was posted just before, " +
          "in its own message.",
        env: {
          TRUFFLEHOG_RESULT: "failure",
          TRUFFLEHOG_VERIFIED: "1",
          TRUFFLEHOG_LOCATIONS_POST: "success",
        },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "run-failed",
        when:
          "No scan produced a result: every job failed or was cancelled, and the alerts " +
          "could not be read.",
        env: {
          REPORTS_DOWNLOAD: "failure",
          SOURCE_RESULT: "failure",
          SOURCE_REPORT: ABSENT,
          RELEASE_RESULT: "cancelled",
          RELEASE_REPORT: ABSENT,
          RELEASE_TAG: "",
          SIGNATURE_RESULT: "cancelled",
          SIGNATURE: "",
          GITLEAKS_RESULT: "cancelled",
          GITLEAKS_FINDINGS: "",
          TRUFFLEHOG_RESULT: "failure",
          TRUFFLEHOG_VERIFIED: "",
          DEPENDABOT_ALERTS: ABSENT,
          CODE_SCANNING_ALERTS: ABSENT,
          DEPENDABOT_OPEN: "",
          DEPENDABOT_OLDEST_DAYS: "",
        },
      },
      {
        case: "run-cancelled",
        when:
          "The run was cancelled while TruffleHog and the release scan ran: the parts that " +
          "ended still report, and the cancelled ones are marked.",
        env: {
          RELEASE_RESULT: "cancelled",
          RELEASE_REPORT: ABSENT,
          RELEASE_TAG: "",
          TRUFFLEHOG_RESULT: "cancelled",
          TRUFFLEHOG_VERIFIED: "",
        },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "trufflehog-failed",
        when: "TruffleHog could not scan the history, so it verified nothing either way.",
        env: { TRUFFLEHOG_RESULT: "failure", TRUFFLEHOG_VERIFIED: "" },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "gitleaks-failed",
        when: "gitleaks could not scan the history, or its findings did not reach code scanning.",
        env: { GITLEAKS_RESULT: "failure", GITLEAKS_FINDINGS: "" },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "source-report-missing",
        when:
          "The source scan passed but its report did not reach the notify job, so the part " +
          "cannot read clean.",
        env: { REPORTS_DOWNLOAD: "failure", SOURCE_REPORT: ABSENT },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "alerts-not-read",
        when: "The open Dependabot and code scanning alerts could not be read.",
        env: { DEPENDABOT_ALERTS: ABSENT, CODE_SCANNING_ALERTS: ABSENT },
      },
      {
        case: "dependabot-not-counted",
        when: "The open Dependabot pull requests could not be counted.",
        env: { DEPENDABOT_OPEN: "", DEPENDABOT_OLDEST_DAYS: "" },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "locations-not-posted",
        when:
          "TruffleHog verified a secret, but the post of where it is did not succeed, so " +
          "this message is the only one.",
        env: {
          TRUFFLEHOG_RESULT: "failure",
          TRUFFLEHOG_VERIFIED: "2",
          TRUFFLEHOG_LOCATIONS_POST: "failure",
        },
        files: { DEPENDABOT_ALERTS: NO_ALERTS, CODE_SCANNING_ALERTS: NO_ALERTS },
      },
      {
        case: "worst-case",
        when:
          "Every part finds the most it can, with hostile text from the vulnerability " +
          "database and the alerts, on a long branch name: the message still fits Slack.",
        env: {
          GITHUB_REF_NAME: LONG_BRANCH,
          SOURCE_RESULT: "failure",
          RELEASE_RESULT: "failure",
          RELEASE_TAG: SPECIAL,
          SIGNATURE_RESULT: "failure",
          SIGNATURE: "2",
          GITLEAKS_RESULT: "failure",
          GITLEAKS_FINDINGS: "120",
          TRUFFLEHOG_RESULT: "failure",
          TRUFFLEHOG_VERIFIED: "3",
          TRUFFLEHOG_LOCATIONS_POST: "failure",
          DEPENDABOT_OPEN: "40",
          DEPENDABOT_OLDEST_DAYS: "120",
        },
        files: {
          SOURCE_REPORT: worstCaseReport(40),
          RELEASE_REPORT: worstCaseReport(40),
          DEPENDABOT_ALERTS: worstCaseAlerts(60),
          CODE_SCANNING_ALERTS: worstCaseAlerts(60),
        },
      },
      {
        case: "fallback",
        when:
          "The post above did not succeed, here because Node could not be set up, so the " +
          "job's last step posts this with bash, jq and curl.",
        main: runFailedStep("security.yml"),
      },
    ],
  },
  {
    message: "security-verified-secrets",
    channel: "security",
    secretName: "PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
    main: securityMain,
    env: { GITHUB_EVENT_NAME: "schedule", SLACK_NOTICE: "verified-secrets" },
    cases: [
      {
        case: "alert",
        when:
          "TruffleHog verifies secrets in the history: where each one is goes to Slack only, " +
          "since the public log leaves it out.",
        files: {
          LOCATIONS_FILE:
            "• Github: internal/provider/x_test.go, line 7, commit fedcba987654\n" +
            `• Stripe: ${SPECIAL}, line 2, commit 0123456789ab\n`,
        },
      },
      {
        case: "nothing-found",
        when: "The scan wrote no location, so nothing is posted.",
        env: { LOCATIONS_FILE: ABSENT },
      },
      {
        case: "post-refused",
        when:
          "Slack refuses where the secrets are, here because the webhook was removed, so the " +
          "step fails and the scan's message says this post did not succeed.",
        files: {
          LOCATIONS_FILE: "• Github: internal/provider/x_test.go, line 7, commit fedcba987654\n",
        },
        slackAnswer: { status: 404, body: "no_service" },
      },
      {
        case: "worst-case",
        when:
          "A test of the limits, not a real run: 200 verified secrets in files with hostile " +
          "names, so the list is cut to fit Slack.",
        files: {
          LOCATIONS_FILE: Array.from(
            { length: 200 },
            (_, index) =>
              `• ${ONE_LINE}${index}: ${ONE_LINE}/${index}.go, line ${index}, ` +
              "commit 0123456789ab\n",
          ).join(""),
        },
      },
    ],
  },
  {
    message: "release",
    channel: "rnd",
    secretName: "PERMITIO_RND_SLACK_WEBHOOK_URL",
    main: releaseMain,
    env: {
      ...RELEASE_JOBS_PASSED,
      GITHUB_EVENT_NAME: "push",
      GITHUB_REF_NAME: "v1.2.0",
      RELEASE_TAG: "v1.2.0",
      LATEST_TAG: "v1.2.0",
    },
    cases: [
      {
        case: "published",
        when: "Every job passed: the release is published, verified and Latest.",
      },
      {
        case: "prerelease",
        when: "Every job passed for a tag with a pre-release suffix.",
        env: { GITHUB_REF_NAME: "v1.2.0-rc.1", RELEASE_TAG: "v1.2.0-rc.1", LATEST_TAG: "v1.1.0" },
      },
      {
        case: "checks-failed",
        when:
          "Publish passed but a later job did not, so the release is out but not fully " +
          "checked.",
        env: { VERIFY_RESULT: "failure" },
      },
      {
        case: "failed",
        when: "A job before Publish failed, so nothing was published.",
        env: {
          SCAN_RESULT: "failure",
          ARTIFACTS_RESULT: "skipped",
          ATTEST_RESULT: "skipped",
          PUBLISH_RESULT: "skipped",
          VERIFY_RESULT: "skipped",
        },
      },
      {
        case: "hostile-tag",
        when: "The tag job refused a tag that is not a version; the alert shows it as written.",
        env: {
          ...Object.fromEntries(Object.keys(RELEASE_JOBS_PASSED).map((job) => [job, "skipped"])),
          TAG_RESULT: "failure",
          GITHUB_REF_NAME: `v${SPECIAL}`,
          RELEASE_TAG: `v${SPECIAL}`,
        },
      },
      {
        case: "not-latest",
        when:
          "Every job passed for a release older than the Latest one, such as a fix to an " +
          "earlier version.",
        env: { GITHUB_REF_NAME: "v1.1.3", RELEASE_TAG: "v1.1.3", LATEST_TAG: "v1.2.0" },
      },
      {
        case: "latest-unknown",
        when: "Every job passed, but the Latest release could not be read.",
        env: { LATEST_TAG: "" },
      },
      {
        case: "run-cancelled",
        when: "The run was cancelled while the tests ran, so nothing was published.",
        env: {
          TESTS_RESULT: "cancelled",
          BUILD_RESULT: "skipped",
          SCAN_RESULT: "skipped",
          ARTIFACTS_RESULT: "skipped",
          ATTEST_RESULT: "skipped",
          PUBLISH_RESULT: "skipped",
          VERIFY_RESULT: "skipped",
        },
      },
      {
        case: "post-refused",
        when:
          "Slack refuses the announcement, here because the webhook was removed, so the " +
          "notify job fails and its last step posts that the run failed.",
        slackAnswer: { status: 404, body: "no_service" },
      },
      {
        case: "worst-case",
        when:
          "A test of the limits, not a real run: every job failed, on a tag of hostile text " +
          "that the tag job refused.",
        env: {
          ...Object.fromEntries(Object.keys(RELEASE_JOBS_PASSED).map((job) => [job, "failure"])),
          GITHUB_REF_NAME: `v1.2.0-${LONG_BRANCH}`,
          RELEASE_TAG: `v1.2.0-${LONG_BRANCH}`,
        },
      },
      {
        case: "fallback",
        when:
          "The message did not succeed, here because the checkout failed after the release " +
          "was published, so the job's last step posts this with bash, jq and curl.",
        main: runFailedStep("release.yml"),
      },
    ],
  },
  {
    message: "api-drift",
    channel: "rnd",
    secretName: "PERMITIO_RND_SLACK_WEBHOOK_URL",
    main: apiDriftMain,
    env: { GITHUB_EVENT_NAME: "schedule", DRIFT_RESULT: "success", DRIFT_STATUS: "0" },
    cases: [
      {
        case: "nothing-found",
        when: "A scheduled check ran and passed, so nothing is posted.",
      },
      {
        case: "passed",
        when: "A manual check ran and passed.",
        env: { GITHUB_EVENT_NAME: "workflow_dispatch" },
      },
      {
        case: "drift",
        when: "The live spec drifted from the vendored one, or the coverage check found problems.",
        env: { DRIFT_STATUS: "1" },
      },
      {
        case: "did-not-run",
        when: "The check did not run (apicoverage exit 2), so the drift job failed.",
        env: { DRIFT_RESULT: "failure", DRIFT_STATUS: "2" },
      },
      {
        case: "no-result",
        when: "The drift job stopped before the check, here because the spec was not fetched.",
        env: { DRIFT_RESULT: "failure", DRIFT_STATUS: "" },
      },
      {
        case: "fallback",
        when:
          "The post above did not succeed, here because Node could not be set up, so the " +
          "job's last step posts this with bash, jq and curl.",
        env: { DRIFT_RESULT: "success" },
        main: runFailedStep("coverage.yml"),
      },
    ],
  },
  {
    message: "scratch-env-sweep",
    channel: "rnd",
    secretName: "PERMITIO_RND_SLACK_WEBHOOK_URL",
    main: sweepMain,
    env: {
      GITHUB_EVENT_NAME: "schedule",
      SWEEP_RESULT: "success",
      SWEEP_EXIT: "0",
      FOUND: "0",
      DELETED: "0",
      FAILED: "0",
      MODE: "dry-run",
      MAX_AGE_HOURS: "6",
    },
    cases: [
      {
        case: "nothing-found",
        when: "A scheduled sweep found no leftover, so the notify job does not run.",
      },
      {
        case: "none-found-manual",
        when: "A manual sweep found no leftover.",
        env: { GITHUB_EVENT_NAME: "workflow_dispatch" },
      },
      {
        case: "found",
        when: "The sweep found leftovers and only listed them (the default).",
        env: { FOUND: "3" },
      },
      {
        case: "deleted",
        when: "The sweep was asked to delete, and deleted every leftover it found.",
        env: { FOUND: "3", DELETED: "3", MODE: "delete" },
      },
      {
        case: "could-not-delete",
        when: "A leftover it tried to delete may still exist (scratchenv exit 1).",
        env: NOT_ALL_DELETED,
      },
      {
        case: "did-not-run",
        when: "The sweep could not list the environments (scratchenv exit 2).",
        env: {
          SWEEP_RESULT: "failure",
          SWEEP_EXIT: "2",
          FOUND: undefined,
          DELETED: undefined,
          FAILED: undefined,
        },
      },
      {
        case: "job-stopped",
        when:
          "The sweep job failed before the sweep wrote its counts, for example when the " +
          "build of scratchenv failed.",
        env: { SWEEP_RESULT: "failure", ...NO_SWEEP_COUNTS, MODE: "" },
      },
      {
        case: "job-cancelled",
        when: "The sweep job was cancelled while the sweep deleted, before it wrote its counts.",
        env: { SWEEP_RESULT: "cancelled", ...NO_SWEEP_COUNTS, MODE: "delete" },
      },
      {
        case: "post-refused",
        when:
          "Slack refuses the sweep alert, here because the webhook was removed, so the notify " +
          "job fails and its last step posts that the run failed.",
        env: NOT_ALL_DELETED,
        slackAnswer: { status: 404, body: "no_service" },
      },
      {
        case: "worst-case",
        when:
          "A test of the limits, not a real run: large counts and a long branch name that " +
          "starts with special characters.",
        env: {
          ...NOT_ALL_DELETED,
          GITHUB_REF_NAME: HOSTILE_BRANCH,
          FOUND: "123456",
          DELETED: "123000",
          FAILED: "456",
        },
      },
      {
        case: "fallback",
        when:
          "The post above did not succeed, here because Node could not be set up, so the " +
          "job's last step posts this with bash, jq and curl.",
        env: NOT_ALL_DELETED,
        main: runFailedStep("scratch-env-sweep.yml"),
      },
    ],
  },
];

// ---------------------------------------------------------------------------
// Running the cases

function defined(env: CaseEnv): Record<string, string> {
  const result: Record<string, string> = {};
  for (const [name, value] of Object.entries(env)) {
    if (value !== undefined) {
      result[name] = value;
    }
  }
  return result;
}

/**
 * What the message's script posts for the case: run as a step, with its webhook set. The
 * step must pass, or fail when the case has Slack refuse the post.
 */
async function runCase(message: PreviewMessage, entry: PreviewCase): Promise<Preview> {
  const dir = await mkdtemp(join(tmpdir(), "slack-previews-"));
  try {
    const files: Record<string, string> = {};
    for (const [name, content] of Object.entries(entry.files ?? {})) {
      const path = join(dir, name);
      await writeFile(path, content);
      files[name] = path;
    }
    const env = defined({
      ...RUNNER_ENV,
      [message.secretName]: WEBHOOK,
      ...message.env,
      ...entry.env,
      ...files,
    });
    const answer = entry.slackAnswer;
    const { io, recorded } = recordingIo(
      env,
      answer === undefined ? undefined : [new Response(answer.body, { status: answer.status })],
    );
    const status = await (entry.main ?? message.main)(io);
    const expected = answer === undefined || (answer.status >= 200 && answer.status < 300) ? 0 : 1;
    // A post Slack answers with a 5xx is tried again, with the same payload.
    const payloads = new Set(posted(recorded).map((payload) => JSON.stringify(payload)));
    if (status !== expected || payloads.size > 1) {
      throw new Error(
        `${message.message}--${entry.case}: exit ${status}, not ${expected}, and ` +
          `${payloads.size} different posts. ${recorded.lines.join(" | ")}`,
      );
    }
    const [payload] = posted(recorded);
    return {
      message: message.message,
      case: entry.case,
      channel: message.channel,
      when: entry.when,
      payload: payload === undefined ? null : validatePayload(payload),
      ...(answer === undefined ? {} : { slackAnswer: answer, log: recorded.lines }),
    };
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
}

/** Every case of every message, in the order MESSAGES lists them. */
export async function buildPreviews(): Promise<Preview[]> {
  const previews: Preview[] = [];
  for (const message of MESSAGES) {
    for (const entry of message.cases) {
      previews.push(await runCase(message, entry));
    }
  }
  return previews;
}

export function previewFile(preview: Preview): string {
  return `${preview.message}--${preview.case}.json`;
}

export function previewJson(preview: Preview): string {
  return `${JSON.stringify(preview, null, 2)}\n`;
}

/** The Block Kit Builder page that renders the payload's blocks. */
export function blockKitBuilderUrl(payload: SlackPayload): string {
  return `${BLOCK_KIT_BUILDER}${encodeURIComponent(JSON.stringify({ blocks: payload.blocks }))}`;
}

async function writePreviews(): Promise<void> {
  const previews = await buildPreviews();
  const files = new Set(previews.map(previewFile));
  for (const file of await readdir(PREVIEWS_DIR)) {
    if (file.endsWith(".json") && !files.has(file)) {
      await unlink(join(PREVIEWS_DIR, file));
      console.log(`Deleted ${file}: no case writes it.`);
    }
  }
  for (const preview of previews) {
    await writeFile(join(PREVIEWS_DIR, previewFile(preview)), previewJson(preview));
    const shown =
      preview.payload === null ? "nothing is posted" : blockKitBuilderUrl(preview.payload);
    console.log(`${previewFile(preview)}: ${shown}`);
  }
}

if (import.meta.main) {
  await writePreviews();
}
