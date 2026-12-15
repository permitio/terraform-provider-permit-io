// Posts the result of the API spec drift check (.github/workflows/coverage.yml) to the R&D
// channel, through slack.ts: its notify job runs `node .github/scripts/api-drift-slack.ts`
// after the drift job, whatever that job's result. The drift job runs apicoverage against
// the live Permit API spec and passes on its exit code; this script words it.
//
// - A scheduled run whose check ran and passed, in a job that succeeded, posts nothing. A
//   manual run that passed posts that it passed, so the Slack path can be tried on demand.
// - Anything else is an alert, which says which of these happened, in red:
//   - the live spec drifted from the vendored one, or the coverage check found problems;
//   - the check did not run (apicoverage exit 2);
//   - the job stopped before the check gave a result (the spec could not be fetched, ...),
//     or after it.
//   The details stay in the job summary: they hold text from the live spec.
// Every message ends with the branch, the commit and a link to the run.
//
// Input, through the environment:
// - PERMITIO_RND_SLACK_WEBHOOK_URL: the R&D channel's incoming webhook,
//   https://hooks.slack.com/services/... When it is not set, slack.ts's runStep fails the
//   step on the upstream repository, and skips the post with a notice on a fork.
// - DRIFT_RESULT: the drift job's result.
// - DRIFT_STATUS: apicoverage's exit code, 0 (no drift, check passed), 1 (drift or
//   findings) or 2 (did not run); empty when the job stopped before the check ran.
// - GITHUB_EVENT_NAME, GITHUB_SERVER_URL, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_SHA
//   and GITHUB_REF_NAME come from the runner.
//
// Exit codes are runStep's (slack.ts): 0 posted, nothing to post, or no webhook on a
// fork (a notice); 1 Slack did not take the message, PERMITIO_RND_SLACK_WEBHOOK_URL is not a Slack
// webhook, or it is not set on the upstream repository; 2 an input is missing or invalid.
// On 1 or 2 the notify job's last step posts that the run failed, without this script.

import {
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
  type RunContext,
  runContext,
  runStep,
  section,
  type SlackPayload,
} from "./slack.ts";

export const SECRET_NAME = "PERMITIO_RND_SLACK_WEBHOOK_URL";
const STATUSES = ["0", "1", "2"] as const;
type Status = (typeof STATUSES)[number];
const SPEC = "`coverage/openapi.json`";

export interface DriftRun {
  readonly context: RunContext;
  /** Whether a schedule started the run, rather than a person. */
  readonly scheduled: boolean;
  readonly job: JobResult;
  /** apicoverage's exit code; null when the job stopped before the check ran. */
  readonly status: Status | null;
}

export type Level = "alert" | "passed";

const RETRY =
  "There is no result, which is not a clean one. Read the log and run the workflow again.";

/** What happened, in red, for a run that did not pass. */
function failure(run: DriftRun): { title: string; line: string; summary: string } {
  const { job, status } = run;
  switch (status) {
    case "0": {
      return {
        title: "API spec drift check did not complete",
        line:
          `:white_check_mark: The live spec matches ${SPEC} and the coverage check passed.\n` +
          `:x: *The drift job then ${ended(job)}*, so the run is not clean. ` +
          "The run's log says why.",
        summary: `the drift job ${ended(job)} after the check passed`,
      };
    }
    case "1": {
      const after =
        job === "success" ? "" : `\n:x: The drift job then ${ended(job)}; the run's log says why.`;
      return {
        title: "API spec drift found",
        line:
          `:x: *The live Permit API spec drifted from ${SPEC}, or the coverage check found ` +
          "problems.* The job summary lists them; CLAUDE.md's Build &amp; Test section says how " +
          `to update the spec and triage the operations.${after}`,
        summary: "the live spec drifted or the coverage check found problems",
      };
    }
    case "2": {
      return {
        title: "API spec drift check did not complete",
        line: `:x: *The check did not run* (the drift job ${ended(job)}). ${RETRY}`,
        summary: "the check did not run",
      };
    }
    case null: {
      return {
        title: "API spec drift check did not complete",
        line:
          `:x: *The check did not run* (the drift job ${ended(job)}): the job stopped before ` +
          `the check gave a result, such as when the live spec could not be fetched. ${RETRY}`,
        summary: "the check did not run",
      };
    }
  }
}

/**
 * The message for a drift run: a pass on a manual run, an alert for anything but a pass,
 * or null for a scheduled run that passed.
 */
export function buildDriftMessage(
  run: DriftRun,
): { readonly level: Level; readonly payload: SlackPayload } | null {
  const { context } = run;
  const repo = escapeMrkdwn(context.repo);
  if (run.status === "0" && run.job === "success") {
    if (run.scheduled) {
      return null;
    }
    return {
      level: "passed",
      payload: {
        text: `:white_check_mark: API spec drift check passed in ${repo}.`,
        blocks: [
          section(
            `:white_check_mark: *API spec drift check passed: ${repo}*. The live Permit API ` +
              `spec matches ${SPEC} and the coverage check passed.`,
          ),
          contextBlock(context),
        ],
        unfurl_links: false,
        unfurl_media: false,
      },
    };
  }
  const { title, line, summary } = failure(run);
  return {
    level: "alert",
    payload: {
      text: `:rotating_light: ${title} in ${repo}: ${summary}.`,
      blocks: [
        header(`:rotating_light: ${title}: ${context.repo}`),
        section(line),
        section("The provider maintainers own this run and fix it before the next scheduled run."),
        contextBlock(context),
      ],
      unfurl_links: false,
      unfurl_media: false,
    },
  };
}

function readStatus(env: Env): Status | null {
  const value = env["DRIFT_STATUS"] ?? "";
  if (value === "") {
    return null;
  }
  const status = STATUSES.find((known) => known === value);
  if (status === undefined) {
    throw new InputError(`DRIFT_STATUS is "${value}", not 0, 1, 2 or empty.`);
  }
  return status;
}

export function readDriftRun(env: Env): DriftRun {
  return {
    context: runContext(env),
    scheduled: env["GITHUB_EVENT_NAME"] === "schedule",
    job: jobResult(env, "DRIFT_RESULT"),
    status: readStatus(env),
  };
}

function build(env: Env): Message | { readonly nothing: string } {
  const message = buildDriftMessage(readDriftRun(env));
  if (message === null) {
    return { nothing: "The scheduled check ran and passed, so nothing is posted." };
  }
  return {
    payload: message.payload,
    what: message.level === "alert" ? "the API spec drift alert" : "the API spec drift pass",
    secretName: SECRET_NAME,
    notConfigured:
      `${SECRET_NAME} is not shared with this repository, so the API spec drift result was not ` +
      "posted. Share the organization secret with this repository to post it.",
  };
}

/** Builds the drift message and posts it. Returns the exit code. */
export async function main(io: Io): Promise<number> {
  return runStep(io, async () => build(io.env));
}

if (import.meta.main) {
  process.exitCode = await main(processIo());
}
