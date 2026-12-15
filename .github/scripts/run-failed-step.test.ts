// Runs each Slack notify job's last step, "Post that the run failed", from its workflow
// (run-failed-step.ts), and checks that validatePayload takes what it posts as it is: for
// a plain run, and for a tag, a branch and a detail that try to ping, link, format or run
// past Slack's limits.
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { fillExpressions, runFailedStep } from "./run-failed-step.ts";
import {
  ended,
  JOB_RESULTS,
  type SlackPayload,
  TRUNCATED,
  UPSTREAM_REPOSITORY as UPSTREAM,
  validatePayload,
} from "./slack.ts";
import { posted, recordingIo, RUNNER_ENV, WEBHOOK } from "./slack-testing.ts";

const WORKFLOWS = [
  {
    file: "security.yml",
    secret: "PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL",
    shows: "GITHUB_REF_NAME",
  },
  { file: "release.yml", secret: "PERMITIO_RND_SLACK_WEBHOOK_URL", shows: "GITHUB_REF_NAME" },
  { file: "coverage.yml", secret: "PERMITIO_RND_SLACK_WEBHOOK_URL", shows: "GITHUB_REF_NAME" },
  {
    file: "scratch-env-sweep.yml",
    secret: "PERMITIO_RND_SLACK_WEBHOOK_URL",
    shows: "GITHUB_REF_NAME",
  },
] as const;

const BASE_ENV = {
  ...RUNNER_ENV,
  GITHUB_EVENT_NAME: "schedule",
  PUBLISH_RESULT: "failure",
  DRIFT_RESULT: "failure",
  SWEEP_RESULT: "failure",
};

const RUN_LINK =
  "<https://github.com/permitio/terraform-provider-permit-io/actions/runs/42|View the run>";

// Text that tries to ping, link and format itself, with control and format characters.
const SPECIAL =
  "<!channel> @here & *bold* _it_ ~s~ `code` |pipe| <https://evil.example|click> " +
  "\u202Ertl\u200B \u{1F680}\nnext line\ttab\u0007";

// Tag or branch names that try what SPECIAL does, or run past Slack's 3000 characters
// once escaped: every `&` becomes five, and an emoji counts as two.
const HOSTILE = [
  { name: "special characters", value: SPECIAL },
  { name: "special characters, long", value: `${SPECIAL} `.repeat(80) },
  { name: "ampersands", value: "&".repeat(3000) },
  { name: "emoji", value: "\u{1F680}".repeat(3000) },
  { name: "angle brackets after text", value: `release-${"<".repeat(3000)}` },
];

async function runStep(
  file: string,
  env: Readonly<Record<string, string>>,
): Promise<{ status: number; payloads: SlackPayload[]; urls: string[]; lines: string[] }> {
  const { io, recorded } = recordingIo({ ...BASE_ENV, ...env });
  const status = await runFailedStep(file)(io);
  return {
    status,
    payloads: posted(recorded),
    urls: recorded.calls.map((call) => call.url),
    lines: recorded.lines,
  };
}

function sectionText(payload: SlackPayload): string {
  const section = payload.blocks[1];
  assert.ok(section?.type === "section" && "text" in section, "no section text");
  return section.text.text;
}

describe("the post that the run failed", () => {
  for (const { file, secret, shows } of WORKFLOWS) {
    it(`${file}: posts valid Block Kit, as written, to the job's webhook`, async () => {
      const { status, payloads, urls, lines } = await runStep(file, { [secret]: WEBHOOK });

      assert.equal(status, 0, lines.join("\n"));
      assert.deepEqual(lines, ["Posted that the run failed to Slack."]);
      assert.deepEqual(urls, [WEBHOOK]);
      const [payload] = payloads;
      assert.ok(payload !== undefined);
      assert.deepEqual(validatePayload(payload), payload);
      assert.equal(payload.blocks[0]?.type, "header");
      assert.match(payload.text, /^:(rotating_light|x): .+ failed$/);
      assert.ok(sectionText(payload).includes(BASE_ENV[shows]), sectionText(payload));
      assert.deepEqual(payload.blocks[2], {
        type: "context",
        elements: [{ type: "mrkdwn", text: RUN_LINK }],
      });
    });

    for (const { name, value } of HOSTILE) {
      it(`${file}: keeps a tag or branch of ${name} inert and within Slack's limits`, async () => {
        const env = { [secret]: WEBHOOK, GITHUB_REF_NAME: value };
        const { status, payloads, lines } = await runStep(file, env);

        assert.equal(status, 0, lines.join("\n"));
        const [payload] = payloads;
        assert.ok(payload !== undefined);
        // validatePayload throws on a ping, a link or an unescaped `&`, `<` or `>`, and
        // cuts a text over Slack's limit, which would show TRUNCATED.
        assert.deepEqual(validatePayload(payload), payload);
        assert.ok(!JSON.stringify(payload).includes(TRUNCATED));
        // The control and format characters the step must strip.
        // oxlint-disable-next-line no-control-regex
        assert.doesNotMatch(sectionText(payload), /[\n\t\u0007\u202E]|[^@]\u200B/u);
      });
    }

    it(`${file}: fails without its webhook on ${UPSTREAM}, and posts nothing`, async () => {
      const { status, payloads, lines } = await runStep(file, {});

      assert.equal(status, 1);
      assert.deepEqual(payloads, []);
      assert.deepEqual(lines, [
        `::error title=Slack not configured::${secret} is not set, so Slack was not told ` +
          "that this run failed.",
      ]);
    });
  }

  for (const [where, env] of [
    ["a fork", { GITHUB_REPOSITORY: "someone/terraform-provider-permit-io" }],
    ["a pull request", { GITHUB_EVENT_NAME: "pull_request" }],
    ["a pull_request_target run", { GITHUB_EVENT_NAME: "pull_request_target" }],
  ] as const) {
    it(`logs a notice and posts nothing without its webhook on ${where}`, async () => {
      const { status, payloads, lines } = await runStep("coverage.yml", env);

      assert.equal(status, 0);
      assert.deepEqual(payloads, []);
      assert.deepEqual(lines, [
        "::notice title=Slack not configured::PERMITIO_RND_SLACK_WEBHOOK_URL is not set, " +
          "so Slack was not told that this run failed.",
      ]);
    });
  }

  for (const webhook of [
    "http://hooks.slack.com/services/T000/B000/x",
    "https://hooks.slack.com.evil.example/services/T000/B000/x",
    "https://evil.example/services/T000/B000/x",
    "https://hooks.slack.com/services/T000/B000/x?y=<z>",
  ]) {
    it(`refuses the webhook ${webhook}, and posts nothing`, async () => {
      const { status, payloads, lines } = await runStep("coverage.yml", {
        PERMITIO_RND_SLACK_WEBHOOK_URL: webhook,
      });

      assert.equal(status, 1);
      assert.deepEqual(payloads, []);
      assert.deepEqual(lines, [
        "::error title=Slack post failed::PERMITIO_RND_SLACK_WEBHOOK_URL is not an " +
          "https://hooks.slack.com/services/ URL.",
      ]);
      assert.ok(!lines.join("\n").includes(webhook));
    });
  }

  it("takes the webhook's first line, without the spaces around it", async () => {
    const { status, urls } = await runStep("coverage.yml", {
      PERMITIO_RND_SLACK_WEBHOOK_URL: `  ${WEBHOOK}  \nsecond line`,
    });

    assert.equal(status, 0);
    assert.deepEqual(urls, [WEBHOOK]);
  });

  it("throws when Slack refuses the post, which the stand-in curl cannot show", async () => {
    const { io } = recordingIo({ ...BASE_ENV, PERMITIO_RND_SLACK_WEBHOOK_URL: WEBHOOK }, [
      new Response("invalid_blocks", { status: 400 }),
    ]);

    await assert.rejects(runFailedStep("coverage.yml")(io), /Slack answered 400/);
  });

  it("throws for a workflow with no such step", async () => {
    const { io } = recordingIo(BASE_ENV);

    await assert.rejects(runFailedStep("test.yml")(io), /test\.yml has no notify step/);
  });
});

describe("how the post that the run failed says a job ended", () => {
  const job = { file: "release.yml", env: { PERMITIO_RND_SLACK_WEBHOOK_URL: WEBHOOK } };

  for (const result of JOB_RESULTS) {
    it(`says a job that ended ${result} ${ended(result)}, as the Slack scripts do`, async () => {
      const { payloads } = await runStep(job.file, { ...job.env, PUBLISH_RESULT: result });

      const [payload] = payloads;
      assert.ok(payload !== undefined);
      assert.ok(
        sectionText(payload).endsWith(
          `could not post its result. The Publish job ${ended(result)}.`,
        ),
        sectionText(payload),
      );
    });
  }

  it("says a job has no result when GitHub gives none", async () => {
    const { payloads } = await runStep(job.file, { ...job.env, PUBLISH_RESULT: "" });

    assert.ok(payloads[0] !== undefined);
    assert.ok(sectionText(payloads[0]).endsWith("The Publish job has no result."));
  });

  it("adds no job to the security scan's post, which sets no RESULT_OF", async () => {
    const env = { PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: WEBHOOK };
    const { payloads } = await runStep("security.yml", env);

    assert.ok(payloads[0] !== undefined);
    assert.ok(sectionText(payloads[0]).endsWith("nothing is known about this scan."));
  });
});

describe("fillExpressions", () => {
  it("fills in each expression it knows from its variable, and an unset one as empty", () => {
    const env = { GITHUB_REF_NAME: "main", PUBLISH_RESULT: "failure" };

    assert.equal(
      fillExpressions(
        "${{ github.ref_name }}, ${{needs.publish.result}}, ${{ needs.drift.result }}.",
        env,
        "x.yml",
      ),
      "main, failure, .",
    );
  });

  it("throws on an expression it does not know, naming the workflow", () => {
    assert.throws(
      () => fillExpressions("${{ github.actor }}", {}, "x.yml"),
      /x\.yml: "Post that the run failed" uses \$\{\{ github\.actor \}\}/,
    );
  });
});
