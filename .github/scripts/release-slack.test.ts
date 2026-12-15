// Tests for release-slack.ts: `node --test .github/scripts/release-slack.test.ts`.
import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  buildMessage,
  buildReleasePayload,
  main,
  readRelease,
  RELEASE_JOBS,
} from "./release-slack.ts";
import { type Block, InputError, type SlackPayload } from "./slack.ts";
import { posted, recordingIo, RUNNER_ENV, WEBHOOK } from "./slack-testing.ts";

const REPO_URL = "https://github.com/permitio/terraform-provider-permit-io";
const RELEASE_URL = `${REPO_URL}/releases/tag/v1.2.0`;
const RUN_LINK = `<${REPO_URL}/actions/runs/42|View the run>`;

const PASSED = Object.fromEntries(RELEASE_JOBS.map((job) => [job.variable, "success"]));

const ENV = {
  ...RUNNER_ENV,
  ...PASSED,
  GITHUB_REF_NAME: "v1.2.0",
  GITHUB_EVENT_NAME: "push",
  PERMITIO_RND_SLACK_WEBHOOK_URL: WEBHOOK,
  RELEASE_TAG: "v1.2.0",
  LATEST_TAG: "v1.2.0",
};

function announcement(env: Readonly<Record<string, string>>): string {
  return buildReleasePayload(readRelease(env, true)).text;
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

describe("buildReleasePayload", () => {
  it("gives the version, the release, the Terraform Registry, and that it is Latest", () => {
    const payload = buildReleasePayload(readRelease(ENV, true));
    assert.equal(
      payload.text,
      ":rocket: terraform-provider-permit-io 1.2.0 is published: the Latest release.",
    );
    assert.deepEqual(payload.blocks.slice(0, 2), [
      {
        type: "section",
        text: {
          type: "mrkdwn",
          text: ":rocket: *terraform-provider-permit-io 1.2.0 is published*: the Latest release.",
        },
      },
      {
        type: "section",
        fields: [
          { type: "mrkdwn", text: `*Release*\n<${RELEASE_URL}|1.2.0>` },
          {
            type: "mrkdwn",
            text:
              "*Terraform Registry*\n<https://registry.terraform.io/providers/permitio/" +
              "permit-io/1.2.0|permitio/permit-io 1.2.0>",
          },
        ],
      },
    ]);
    assert.equal(
      blockTexts(payload).at(-1),
      `Branch \`main\` · Commit <${REPO_URL}/commit/${RUNNER_ENV.GITHUB_SHA}|0123456> · ` +
        RUN_LINK,
    );
    assert.equal(payload.unfurl_links, false);
  });

  const kinds: [string, Record<string, string>, string, string][] = [
    [
      "a pre-release",
      { RELEASE_TAG: "v1.2.0-rc.1", LATEST_TAG: "v1.1.0" },
      "1.2.0-rc.1",
      "a pre-release",
    ],
    [
      "a release not marked Latest",
      { LATEST_TAG: "v1.3.0" },
      "1.2.0",
      "a release that is not marked Latest",
    ],
    [
      "a release whose Latest could not be read",
      { LATEST_TAG: "" },
      "1.2.0",
      "a release; whether it is Latest could not be read",
    ],
  ];
  for (const [what, changes, version, kind] of kinds) {
    it(`says when it is ${what}`, () => {
      assert.equal(
        announcement({ ...ENV, ...changes }),
        `:rocket: terraform-provider-permit-io ${version} is published: ${kind}.`,
      );
    });
  }
});

describe("readRelease", () => {
  for (const tag of ["1.2.0", "v1.2", "v1.2.0+meta", "v1.2.0-", "v1.2.0-rc_1"]) {
    it(`refuses the tag ${tag} for an announcement`, () => {
      assert.throws(() => readRelease({ ...ENV, RELEASE_TAG: tag }, true), InputError);
    });
  }

  it("names a tag that is not a release tag as it is in an alert", () => {
    const release = readRelease({ ...ENV, RELEASE_TAG: "v1x", TAG_RESULT: "failure" }, false);
    assert.equal(release.version, "v1x");
  });

  it("names main as the branch only once the tag job passed", () => {
    assert.equal(readRelease(ENV, true).context.branch, "main");
    assert.equal(readRelease({ ...ENV, TAG_RESULT: "failure" }, false).context.branch, "v1.2.0");
  });
});

describe("buildMessage", () => {
  it("announces the release when every job passed", () => {
    const message = buildMessage(ENV);
    assert.equal(message.what, "the release announcement");
    assert.equal(message.secretName, "PERMITIO_RND_SLACK_WEBHOOK_URL");
  });

  it("alerts that the release failed, marking each job that did not pass", () => {
    const message = buildMessage({
      ...ENV,
      SCAN_RESULT: "failure",
      ARTIFACTS_RESULT: "skipped",
      ATTEST_RESULT: "skipped",
      PUBLISH_RESULT: "skipped",
      VERIFY_RESULT: "skipped",
    });
    assert.equal(message.what, "that the release failed");
    assert.equal(
      message.payload.text,
      ":x: Release failed: terraform-provider-permit-io 1.2.0. Scan the binaries failed.",
    );
    assert.deepEqual(blockTexts(message.payload).slice(0, 4), [
      ":x: Release failed: terraform-provider-permit-io 1.2.0",
      "*terraform-provider-permit-io 1.2.0 was not published*: Scan the binaries failed. " +
        "The run's log says why.",
      "*Tag*\n`v1.2.0`",
      "*Jobs*\n:white_check_mark: Check the tag\n:white_check_mark: Tests\n" +
        ":white_check_mark: Build\n:x: Scan the binaries failed\n" +
        ":x: Check the release files did not run\n:x: Attest the release files did not run\n" +
        ":x: Publish did not run\n:x: Verify the published release did not run",
    ]);
  });

  it("says no job ran when every job was skipped", () => {
    const skipped = Object.fromEntries(RELEASE_JOBS.map((job) => [job.variable, "skipped"]));
    const message = buildMessage({ ...ENV, ...skipped });
    assert.match(message.payload.text, /\. No job ran\.$/);
  });

  it("alerts that a published release's checks failed when Verify did not pass", () => {
    const message = buildMessage({ ...ENV, VERIFY_RESULT: "failure" });
    assert.equal(message.what, "that the release's checks failed");
    assert.equal(
      message.payload.text,
      ":rotating_light: terraform-provider-permit-io 1.2.0 was published, but its checks did " +
        "not all pass: Verify the published release failed.",
    );
    assert.equal(
      blockTexts(message.payload)[0],
      ":rotating_light: Published, but checks failed: terraform-provider-permit-io 1.2.0",
    );
    assert.ok(blockTexts(message.payload).includes(`*Release*\n<${RELEASE_URL}|1.2.0>`));
  });

  it("escapes a hostile tag in the alert", () => {
    const message = buildMessage({
      ...ENV,
      TAG_RESULT: "failure",
      PUBLISH_RESULT: "skipped",
      RELEASE_TAG: "v<!here>",
    });
    assert.ok(!message.payload.text.includes("<!here>"), message.payload.text);
    assert.ok(blockTexts(message.payload).includes("*Tag*\n`v&lt;!here&gt;`"));
  });
});

describe("main", () => {
  it("posts the announcement to PERMITIO_RND_SLACK_WEBHOOK_URL", async () => {
    const { io, recorded } = recordingIo({
      ...ENV,
      PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: "https://x",
    });
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls[0]?.url, WEBHOOK);
    assert.ok(posted(recorded)[0]?.text.startsWith(":rocket: "));
    assert.deepEqual(recorded.lines, ["Posted the release announcement to Slack."]);
  });

  it("posts that the release failed", async () => {
    const { io, recorded } = recordingIo({ ...ENV, PUBLISH_RESULT: "cancelled" });
    assert.equal(await main(io), 0);
    assert.ok(posted(recorded)[0]?.text.startsWith(":x: Release failed: "));
  });

  it("fails without a webhook on a run of the upstream repository", async () => {
    const { io, recorded } = recordingIo({ ...ENV, PERMITIO_RND_SLACK_WEBHOOK_URL: "" });
    assert.equal(await main(io), 1);
    assert.equal(recorded.calls.length, 0);
    assert.match(
      recorded.lines[0] ?? "",
      /^::error title=Slack not configured::PERMITIO_RND_SLACK_WEBHOOK_URL is not shared/,
    );
  });

  it("skips the post with a notice without a webhook on a fork", async () => {
    const { io, recorded } = recordingIo({
      ...ENV,
      GITHUB_REPOSITORY: "someone/terraform-provider-permit-io",
      PERMITIO_RND_SLACK_WEBHOOK_URL: "",
    });
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls.length, 0);
  });

  it("fails when Slack refuses the post", async () => {
    const { io } = recordingIo(ENV, [new Response("invalid_token", { status: 403 })]);
    assert.equal(await main(io), 1);
  });

  const invalid: [string, string][] = [
    ["TAG_RESULT", ""],
    ["VERIFY_RESULT", "neutral"],
    ["RELEASE_TAG", ""],
    ["RELEASE_TAG", "v1.2"],
    ["GITHUB_RUN_ID", "x"],
  ];
  for (const [name, value] of invalid) {
    it(`exits 2 on ${name}=${JSON.stringify(value)}`, async () => {
      const { io, recorded } = recordingIo({ ...ENV, [name]: value });
      assert.equal(await main(io), 2);
      assert.equal(recorded.calls.length, 0);
    });
  }
});
