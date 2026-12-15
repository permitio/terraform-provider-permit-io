// Tests for api-drift-slack.ts: `node --test .github/scripts/api-drift-slack.test.ts`.
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { buildDriftMessage, type DriftRun, main } from "./api-drift-slack.ts";
import { type Block, runContext, type SlackPayload } from "./slack.ts";
import { posted, recordingIo, RUNNER_ENV, WEBHOOK } from "./slack-testing.ts";

const CONTEXT = runContext(RUNNER_ENV);

function run(changes: Partial<DriftRun> = {}): DriftRun {
  return { context: CONTEXT, scheduled: true, job: "success", status: "0", ...changes };
}

function blockTexts(payload: SlackPayload): string[] {
  return payload.blocks.flatMap((block: Block) => {
    switch (block.type) {
      case "header": {
        return [block.text.text];
      }
      case "context": {
        return block.elements.map((element) => element.text);
      }
      case "section": {
        return "fields" in block ? block.fields.map((field) => field.text) : [block.text.text];
      }
    }
  });
}

describe("buildDriftMessage", () => {
  it("posts nothing for a scheduled run that passed", () => {
    assert.equal(buildDriftMessage(run()), null);
  });

  it("posts that a manual run passed", () => {
    const message = buildDriftMessage(run({ scheduled: false }));
    assert.equal(message?.level, "passed");
    assert.equal(
      message?.payload.text,
      ":white_check_mark: API spec drift check passed in permitio/terraform-provider-permit-io.",
    );
  });

  const alerts: [string, Partial<DriftRun>, string, string][] = [
    [
      "drift",
      { status: "1" },
      "API spec drift found",
      ":x: *The live Permit API spec drifted from `coverage/openapi.json`, or the coverage " +
        "check found problems.* The job summary lists them; CLAUDE.md's Build &amp; Test section " +
        "says how to update the spec and triage the operations.",
    ],
    [
      "drift in a job that then failed",
      { status: "1", job: "failure" },
      "API spec drift found",
      ":x: *The live Permit API spec drifted from `coverage/openapi.json`, or the coverage " +
        "check found problems.* The job summary lists them; CLAUDE.md's Build &amp; Test section " +
        "says how to update the spec and triage the operations.\n:x: The drift job then " +
        "failed; the run's log says why.",
    ],
    [
      "a check that did not run",
      { status: "2", job: "failure" },
      "API spec drift check did not complete",
      ":x: *The check did not run* (the drift job failed). There is no result, which is not " +
        "a clean one. Read the log and run the workflow again.",
    ],
    [
      "a job that stopped before the check",
      { status: null, job: "cancelled" },
      "API spec drift check did not complete",
      ":x: *The check did not run* (the drift job was cancelled): the job stopped before the " +
        "check gave a result, such as when the live spec could not be fetched. There is no " +
        "result, which is not a clean one. Read the log and run the workflow again.",
    ],
    [
      "a job that failed after the check passed",
      { status: "0", job: "failure" },
      "API spec drift check did not complete",
      ":white_check_mark: The live spec matches `coverage/openapi.json` and the coverage check " +
        "passed.\n:x: *The drift job then failed*, so the run is not clean. " +
        "The run's log says why.",
    ],
  ];
  for (const [what, changes, title, line] of alerts) {
    it(`alerts on ${what}, scheduled or not`, () => {
      for (const scheduled of [true, false]) {
        const message = buildDriftMessage(run({ ...changes, scheduled }));
        assert.equal(message?.level, "alert");
        const texts = blockTexts(message?.payload ?? assert.fail());
        assert.equal(texts[0], `:rotating_light: ${title}: permitio/terraform-provider-permit-io`);
        assert.equal(texts[1], line);
      }
    });
  }
});

describe("main", () => {
  const ENV = {
    ...RUNNER_ENV,
    GITHUB_EVENT_NAME: "schedule",
    PERMITIO_RND_SLACK_WEBHOOK_URL: WEBHOOK,
    DRIFT_RESULT: "success",
    DRIFT_STATUS: "1",
  };

  it("posts the alert to PERMITIO_RND_SLACK_WEBHOOK_URL", async () => {
    const { io, recorded } = recordingIo(ENV);
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls[0]?.url, WEBHOOK);
    assert.ok(posted(recorded)[0]?.text.startsWith(":rotating_light: API spec drift found"));
    assert.deepEqual(recorded.lines, ["Posted the API spec drift alert to Slack."]);
  });

  it("posts nothing for a scheduled run that passed", async () => {
    const { io, recorded } = recordingIo({ ...ENV, DRIFT_STATUS: "0" });
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls.length, 0);
  });

  it("posts the pass of a manual run", async () => {
    const { io, recorded } = recordingIo({
      ...ENV,
      GITHUB_EVENT_NAME: "workflow_dispatch",
      DRIFT_STATUS: "0",
    });
    assert.equal(await main(io), 0);
    assert.deepEqual(recorded.lines, ["Posted the API spec drift pass to Slack."]);
  });

  it("fails without a webhook on a run of the upstream repository", async () => {
    const { io, recorded } = recordingIo({ ...ENV, PERMITIO_RND_SLACK_WEBHOOK_URL: "" });
    assert.equal(await main(io), 1);
    assert.equal(recorded.calls.length, 0);
  });

  const invalid: [string, string][] = [
    ["DRIFT_RESULT", ""],
    ["DRIFT_RESULT", "neutral"],
    ["DRIFT_STATUS", "3"],
    ["DRIFT_STATUS", " 1"],
  ];
  for (const [name, value] of invalid) {
    it(`exits 2 on ${name}=${JSON.stringify(value)}`, async () => {
      const { io, recorded } = recordingIo({ ...ENV, [name]: value });
      assert.equal(await main(io), 2);
      assert.equal(recorded.calls.length, 0);
    });
  }
});
