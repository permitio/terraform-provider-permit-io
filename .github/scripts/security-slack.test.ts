// Tests for security-slack.ts: `node --test .github/scripts/security-slack.test.ts`.
// testdata/security-slack holds reports `vulnscan -json` writes; the vulnscan test
// TestJSONReportMatchesTheSecurityMessageTestData checks that it still writes them.
import assert from "node:assert/strict";
import { mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, it } from "node:test";

import {
  buildScanMessage,
  buildVerifiedSecretsPayload,
  main,
  type OpenAlert,
  parseOpenAlerts,
  parseVulnscanReport,
  readReport,
  type Report,
  type ScanRun,
  type VulnscanReport,
} from "./security-slack.ts";
import { type Block, runContext, type SlackPayload } from "./slack.ts";
import { posted, recordingIo, RUNNER_ENV, WEBHOOK } from "./slack-testing.ts";

const TESTDATA = join(import.meta.dirname, "testdata", "security-slack");
const RELEASE_TO_FIX = join(TESTDATA, "release-to-fix.json");
const SOURCE_ACCEPTED = join(TESTDATA, "source-accepted.json");
const SOURCE_CLEAN = join(TESTDATA, "source-clean.json");
const NO_ALERTS_FILE = join(TESTDATA, "no-alerts.json");
const CONTEXT = runContext(RUNNER_ENV);
const REPO_URL = "https://github.com/permitio/terraform-provider-permit-io";

async function reportOf(path: string): Promise<Report<VulnscanReport>> {
  const report = await readReport(path, parseVulnscanReport);
  assert.equal(report.state, "read");
  return report;
}

const CLEAN_SOURCE = await reportOf(SOURCE_CLEAN);
const CLEAN_RELEASE: Report<VulnscanReport> = {
  state: "read",
  value: {
    ...(CLEAN_SOURCE.state === "read" ? CLEAN_SOURCE.value : assert.fail()),
    mode: "binary",
  },
};
const NO_ALERTS: Report<OpenAlert[]> = { state: "read", value: [] };

/** A run that found nothing, with `changes` on top. */
function run(changes: Partial<ScanRun> = {}): ScanRun {
  return {
    context: CONTEXT,
    download: "success",
    source: { result: "success", report: CLEAN_SOURCE },
    release: { result: "success", report: CLEAN_RELEASE, tag: "v1.0.4" },
    signature: { result: "success", status: "verified" },
    gitleaks: { result: "success", findings: 0 },
    trufflehog: { result: "success", verified: 0, locationsPost: null },
    dependabotAlerts: NO_ALERTS,
    codeScanningAlerts: NO_ALERTS,
    dependabot: { open: 2, oldestDays: 3 },
    ...changes,
  };
}

/** A run in which no scan produced a result. */
const NOTHING_SCANNED = run({
  download: "failure",
  source: { result: "failure", report: { state: "missing" } },
  release: { result: "cancelled", report: { state: "missing" }, tag: "" },
  signature: { result: "cancelled", status: null },
  gitleaks: { result: "cancelled", findings: null },
  trufflehog: { result: "failure", verified: null, locationsPost: null },
  dependabotAlerts: { state: "missing" },
  codeScanningAlerts: { state: "missing" },
  dependabot: { open: null, oldestDays: null },
});

function alert(severity: OpenAlert["severity"], subject = "golang.org/x/net"): OpenAlert {
  return {
    severity,
    subject,
    source: "GHSA-aaaa-bbbb-cccc",
    url: `${REPO_URL}/security/dependabot/7`,
    summary: "A flaw",
  };
}

function message(scan: ScanRun) {
  const built = buildScanMessage(scan);
  assert.ok(built !== null, "expected a message");
  return built;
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
        return "fields" in block ? block.fields.map((entry) => entry.text) : [block.text.text];
      }
    }
  });
}

function field(payload: SlackPayload, title: string): string {
  const found = blockTexts(payload).find((text) => text.startsWith(`*${title}`));
  assert.ok(found !== undefined, `no field ${title}`);
  return found.slice(found.indexOf("\n") + 1);
}

const FIELDS = [
  "govulncheck (source)",
  "govulncheck (latest release",
  "Release signature",
  "TruffleHog (verified secrets)",
  "gitleaks (whole history)",
  "Dependabot alerts",
  "Code scanning alerts",
  "Dependabot queue",
] as const;

/** The fields with a line marked :x:, the red mark of a part that failed or did not run. */
function redFields(payload: SlackPayload): string[] {
  return FIELDS.filter((title) =>
    field(payload, title)
      .split("\n")
      .some((line) => line.startsWith(":x:")),
  );
}

async function tempFile(name: string, content: string): Promise<string> {
  const dir = await mkdtemp(join(tmpdir(), "security-slack-"));
  const path = join(dir, name);
  await writeFile(path, content);
  return path;
}

describe("readReport", () => {
  it("reads the reports vulnscan -json writes", async () => {
    const report = await reportOf(RELEASE_TO_FIX);
    assert.ok(report.state === "read");
    assert.deepEqual(
      report.value.toFix.map((vuln) => [vuln.id, vuln.level]),
      [
        ["GO-2024-2611", "called"],
        ["GO-2025-3488", "called"],
      ],
    );
    const accepted = await reportOf(SOURCE_ACCEPTED);
    assert.ok(accepted.state === "read");
    assert.equal(accepted.value.accepted[0]?.reason, "openpgp is not imported by any package");
  });

  it("says when there is no report", async () => {
    assert.deepEqual(await readReport(join(TESTDATA, "absent.json"), parseVulnscanReport), {
      state: "missing",
    });
  });

  const unreadable: [string, string][] = [
    ["{not json", "it is not JSON"],
    ["[]", "The govulncheck report is not a JSON object."],
    [
      JSON.stringify({ mode: "source", result: "done", exit_code: 0 }),
      "The govulncheck report has a result that is not one of pass, fail, did-not-complete.",
    ],
    [
      JSON.stringify({ mode: "source", result: "pass", exit_code: 1 }),
      "The govulncheck report's exit code does not match its result, pass.",
    ],
    [
      JSON.stringify({
        mode: "source",
        result: "fail",
        exit_code: 1,
        unlisted: false,
        scans_complete: 1,
        scans_total: 1,
        to_fix: [{ id: "GO-1", module: "m", version: "v1", fixed: "", summary: "s" }],
        accepted: [],
        stale: [],
        problems: [],
      }),
      "to_fix[0] has a level that is not one of called, imported, required.",
    ],
  ];
  for (const [content, reason] of unreadable) {
    it(`calls ${JSON.stringify(content).slice(0, 40)} unreadable`, async () => {
      const path = await tempFile("report.json", content);
      assert.deepEqual(await readReport(path, parseVulnscanReport), {
        state: "unreadable",
        reason,
      });
    });
  }

  it("reads an alert list and calls a null severity UNKNOWN", async () => {
    const path = await tempFile(
      "alerts.json",
      JSON.stringify([
        { ...alert("HIGH"), severity: "high" },
        { ...alert("LOW"), severity: null },
      ]),
    );
    const report = await readReport(path, parseOpenAlerts);
    assert.ok(report.state === "read");
    assert.deepEqual(
      report.value.map((entry) => entry.severity),
      ["HIGH", "UNKNOWN"],
    );
  });

  it("calls an alert list with an unknown severity unreadable", async () => {
    const path = await tempFile(
      "alerts.json",
      JSON.stringify([{ ...alert("HIGH"), severity: "x" }]),
    );
    assert.deepEqual(await readReport(path, parseOpenAlerts), {
      state: "unreadable",
      reason: "alerts[0] has a severity that is not one of critical, high, medium, low or null.",
    });
  });
});

describe("buildScanMessage", () => {
  it("posts nothing when every part ran and found nothing", () => {
    assert.equal(buildScanMessage(run()), null);
  });

  it("posts nothing for open Dependabot pull requests alone", () => {
    assert.equal(buildScanMessage(run({ dependabot: { open: 9, oldestDays: 40 } })), null);
  });

  it("alerts on the vulnerabilities to fix in the latest release, with each one", async () => {
    const report = await reportOf(RELEASE_TO_FIX);
    const { level, payload } = message(
      run({ release: { result: "success", report, tag: "v1.0.4" } }),
    );
    assert.equal(level, "alert");
    assert.deepEqual(payload.blocks[0], {
      type: "header",
      text: {
        type: "plain_text",
        text: ":rotating_light: Security alert: permitio/terraform-provider-permit-io (main)",
        emoji: true,
      },
    });
    assert.equal(
      blockTexts(payload)[1],
      "*Security scan*: 2 vulnerabilities to fix in the latest release.",
    );
    assert.equal(
      field(payload, "govulncheck (latest release"),
      ":rotating_light: *2 vulnerabilities to fix*: the build and the release fail on them.",
    );
    assert.ok(
      blockTexts(payload).includes(
        "*govulncheck (latest release `v1.0.4`)*\n" +
          ":rotating_light: *2 vulnerabilities to fix*: the build and the release fail on them.",
      ),
    );
    assert.ok(
      blockTexts(payload).includes(
        "*Vulnerabilities to fix in the latest release*\n" +
          "• <https://pkg.go.dev/vuln/GO-2024-2611|GO-2024-2611> `google.golang.org/protobuf` " +
          "`v1.31.0`, called, fixed in `v1.33.0`: Infinite loop in JSON unmarshaling in " +
          "google.golang.org/protobuf\n" +
          "• <https://pkg.go.dev/vuln/GO-2025-3488|GO-2025-3488> `golang.org/x/oauth2` " +
          "`v0.14.0`, called, fixed in `v0.27.0`: Unexpected memory consumption during token " +
          "parsing in golang.org/x/oauth2",
      ),
    );
    assert.deepEqual(redFields(payload), []);
    assert.equal(
      blockTexts(payload).at(-1),
      "Branch `main` · Commit " +
        `<${REPO_URL}/commit/${RUNNER_ENV.GITHUB_SHA}|0123456> · ` +
        `<${REPO_URL}/actions/runs/42|View the run>`,
    );
  });

  it("gives accepted vulnerabilities a notice, with each one's reason", async () => {
    const { level, payload } = message(
      run({ source: { result: "success", report: await reportOf(SOURCE_ACCEPTED) } }),
    );
    assert.equal(level, "notice");
    assert.ok(!payload.blocks.some((block) => block.type === "header"));
    assert.equal(
      blockTexts(payload)[0],
      ":information_source: *Security notice: security scan of " +
        "permitio/terraform-provider-permit-io (main)*: 1 accepted vulnerability in the source.",
    );
    assert.ok(
      blockTexts(payload).includes(
        "*Accepted* (`.github/vulnscan-accept.txt`)\n" +
          "• <https://pkg.go.dev/vuln/GO-2026-5932|GO-2026-5932> `golang.org/x/crypto` " +
          "`v0.57.0` in the source, required: openpgp is not imported by any package",
      ),
    );
    assert.equal(
      field(payload, "govulncheck (source)"),
      ":white_check_mark: No vulnerability to fix.\n" +
        ":information_source: 1 vulnerability accepted in `.github/vulnscan-accept.txt`.",
    );
  });

  it("names every part's result in its fields", () => {
    const { payload } = message(run({ gitleaks: { result: "success", findings: 1 } }));
    assert.deepEqual(
      FIELDS.map((title) => field(payload, title)),
      [
        ":white_check_mark: No vulnerability to fix.",
        ":white_check_mark: No vulnerability to fix.",
        ":white_check_mark: The latest release's checksums are signed by the release key.",
        ":white_check_mark: No verified secret in the history.",
        ":mag: 1 finding in code scanning to review.",
        ":white_check_mark: No open alert.",
        ":white_check_mark: No open alert.",
        ":inbox_tray: 2 open pull requests, the oldest 3 days old.",
      ],
    );
  });

  const alerts: [string, ScanRun, string][] = [
    [
      "a signature that does not verify",
      run({ signature: { result: "failure", status: "not-verified" } }),
      "a latest release whose signature does not verify",
    ],
    [
      "a verified secret",
      run({ trufflehog: { result: "failure", verified: 2, locationsPost: "success" } }),
      "2 verified secrets",
    ],
    [
      "a HIGH Dependabot alert",
      run({ dependabotAlerts: { state: "read", value: [alert("HIGH"), alert("LOW")] } }),
      "1 HIGH/CRITICAL Dependabot alert",
    ],
    [
      "a CRITICAL code scanning alert",
      run({ codeScanningAlerts: { state: "read", value: [alert("CRITICAL")] } }),
      "1 HIGH/CRITICAL code scanning alert",
    ],
  ];
  for (const [what, scan, phrase] of alerts) {
    it(`alerts on ${what}, with no part in red`, () => {
      const { level, payload } = message(scan);
      assert.equal(level, "alert");
      assert.ok(payload.text.includes(phrase), payload.text);
      assert.equal(payload.blocks[0]?.type, "header");
      assert.deepEqual(redFields(payload), []);
    });
  }

  it("lists only the HIGH and CRITICAL alerts, worst first, when there are any", () => {
    const { payload } = message(
      run({
        dependabotAlerts: {
          state: "read",
          value: [alert("LOW", "a"), alert("HIGH", "b"), alert("CRITICAL", "c")],
        },
      }),
    );
    assert.ok(
      blockTexts(payload).includes(
        "*HIGH/CRITICAL Dependabot alerts*\n" +
          `• *CRITICAL* \`c\` <${REPO_URL}/security/dependabot/7|GHSA-aaaa-bbbb-cccc>: A flaw\n` +
          `• *HIGH* \`b\` <${REPO_URL}/security/dependabot/7|GHSA-aaaa-bbbb-cccc>: A flaw`,
      ),
    );
  });

  it("gives alerts below HIGH a notice", () => {
    const { level, payload } = message(
      run({ dependabotAlerts: { state: "read", value: [alert("MEDIUM")] } }),
    );
    assert.equal(level, "notice");
    assert.equal(
      field(payload, "Dependabot alerts"),
      ":large_orange_diamond: 1 open alert, none HIGH/CRITICAL.",
    );
  });

  it("links an alert only to the repository's own alert pages, and escapes its text", () => {
    const hostile = {
      ...alert("HIGH", "x`y"),
      url: "https://example.invalid/security/1",
      source: "<!channel>",
      summary: "<https://example.invalid|click> & <!here>",
    };
    const { payload } = message(run({ dependabotAlerts: { state: "read", value: [hostile] } }));
    const list = blockTexts(payload).find((text) => text.startsWith("*HIGH/CRITICAL"));
    assert.equal(
      list,
      "*HIGH/CRITICAL Dependabot alerts*\n" +
        "• *HIGH* `x’y` &lt;!channel&gt;: " +
        "&lt;https://example.invalid|click&gt; &amp; &lt;!here&gt;",
    );
  });

  it("does not link an alert page whose URL holds a |, which would end the link", () => {
    // The URL parser leaves a | as it is, so only the character check stops it.
    const piped = { ...alert("HIGH"), url: `${REPO_URL}/security/dependabot/7|x` };
    const { payload } = message(run({ dependabotAlerts: { state: "read", value: [piped] } }));
    const list = blockTexts(payload).find((text) => text.startsWith("*HIGH/CRITICAL"));
    assert.ok(list !== undefined && !list.includes("<"), list);
  });

  // Each part that failed, was cancelled or did not run: the phrase the alert gives it,
  // its field, and what that field says.
  const failures: [string, ScanRun, string, (typeof FIELDS)[number], string][] = [
    [
      "a source scan job that failed and left no report",
      run({ source: { result: "failure", report: { state: "missing" } } }),
      "a govulncheck scan of the source that left no report",
      "govulncheck (source)",
      ":x: No report: the job failed and left none. The run's log says why. A quiet run is " +
        "not evidence of a clean scan.",
    ],
    [
      "reports that could not be downloaded",
      run({ download: "failure", source: { result: "success", report: { state: "missing" } } }),
      "a govulncheck scan of the source that left no report",
      "govulncheck (source)",
      ":x: No report: the reports could not be downloaded. The run's log says why. A quiet " +
        "run is not evidence of a clean scan.",
    ],
    [
      "a report that is not JSON",
      run({
        source: { result: "success", report: { state: "unreadable", reason: "it is not JSON" } },
      }),
      "a govulncheck report of the source that could not be read",
      "govulncheck (source)",
      ":x: Its report could not be read: it is not JSON",
    ],
    [
      "a scan that did not complete",
      run({
        source: {
          result: "failure",
          report: {
            state: "read",
            value: {
              ...(CLEAN_SOURCE.state === "read" ? CLEAN_SOURCE.value : assert.fail()),
              result: "did-not-complete",
              scansComplete: 0,
              problems: ["./...: govulncheck exit 1: loading packages: boom"],
            },
          },
        },
      }),
      "a govulncheck scan of the source that did not complete",
      "govulncheck (source)",
      ":x: Did not complete (0 of 1 scans): `./...: govulncheck exit 1: loading packages: boom`",
    ],
    [
      "a stale accept entry",
      run({
        source: {
          result: "failure",
          report: {
            state: "read",
            value: {
              ...(CLEAN_SOURCE.state === "read" ? CLEAN_SOURCE.value : assert.fail()),
              result: "fail",
              stale: ["GO-2026-0001"],
            },
          },
        },
      }),
      "1 stale accept entry",
      "govulncheck (source)",
      ":x: The job failed after the scan; the run's log says why.\n" +
        ":white_check_mark: No vulnerability to fix.\n" +
        ":x: Stale accept entries, which fail the scan: `GO-2026-0001`.",
    ],
    [
      "a signature that was not checked",
      run({ signature: { result: "failure", status: "not-checked" } }),
      "a release signature that was not checked",
      "Release signature",
      ":x: Not checked: the release or the keys could not be read. The run's log says why.",
    ],
    [
      "a release job that stopped before the signature check",
      run({ signature: { result: "cancelled", status: null } }),
      "a release signature that was not checked",
      "Release signature",
      ":x: Not checked: the job was cancelled before the check.",
    ],
    [
      "a TruffleHog scan that did not complete",
      run({ trufflehog: { result: "failure", verified: 0, locationsPost: null } }),
      "a TruffleHog scan that did not complete",
      "TruffleHog (verified secrets)",
      ":x: Did not complete, so the history was not fully scanned. The run's log says why.",
    ],
    [
      "a gitleaks scan that was cancelled",
      run({ gitleaks: { result: "cancelled", findings: null } }),
      "a gitleaks scan that did not complete",
      "gitleaks (whole history)",
      ":x: Cancelled, so the history was not fully scanned. The run's log says why.",
    ],
    [
      "a gitleaks upload that did not finish",
      run({ gitleaks: { result: "failure", findings: 0 } }),
      "a gitleaks upload to code scanning that did not finish",
      "gitleaks (whole history)",
      ":x: No finding in the history, but the upload to code scanning did not finish (the " +
        "job failed), so its alerts are not up to date.",
    ],
    [
      "Dependabot alerts that could not be read",
      run({ dependabotAlerts: { state: "missing" } }),
      "Dependabot alerts that could not be read",
      "Dependabot alerts",
      ":x: Not read: the step that reads them failed. The run's log says why.",
    ],
    [
      "code scanning alerts that are not a list",
      run({ codeScanningAlerts: { state: "unreadable", reason: "The alert list is not a list." } }),
      "code scanning alerts that could not be read",
      "Code scanning alerts",
      ":x: Not read: The alert list is not a list.",
    ],
    [
      "a Dependabot queue that was not counted",
      run({ dependabot: { open: null, oldestDays: null } }),
      "a Dependabot queue that was not counted",
      "Dependabot queue",
      ":x: Not counted: dependabot-queue.sh failed. The run's log says why.",
    ],
  ];
  for (const [what, scan, phrase, title, text] of failures) {
    it(`alerts on ${what} and marks only its part`, () => {
      const { level, payload } = message(scan);
      assert.equal(level, "alert");
      assert.ok(payload.text.includes(phrase), payload.text);
      assert.equal(field(payload, title), text);
      const red = text.split("\n").some((line) => line.startsWith(":x:"));
      assert.deepEqual(redFields(payload), red ? [title] : []);
    });
  }

  it("says the run failed when no scan produced a result", () => {
    const { level, payload } = message(NOTHING_SCANNED);
    assert.equal(level, "alert");
    assert.equal(
      blockTexts(payload)[0],
      ":rotating_light: Security alert: the security scan of " +
        "permitio/terraform-provider-permit-io (main) failed",
    );
    assert.ok(
      payload.text.startsWith(
        ":rotating_light: Security alert: the security scan of " +
          "permitio/terraform-provider-permit-io (main) failed: ",
      ),
    );
    assert.deepEqual(redFields(payload), [...FIELDS]);
  });

  it("does not call the run failed while one scan produced a result", () => {
    const { payload } = message({
      ...NOTHING_SCANNED,
      gitleaks: { result: "success", findings: 0 },
    });
    assert.equal(
      blockTexts(payload)[0],
      ":rotating_light: Security alert: permitio/terraform-provider-permit-io (main)",
    );
  });

  it("says where the verified secrets are when that post went out", () => {
    const { payload } = message(
      run({ trufflehog: { result: "failure", verified: 1, locationsPost: "success" } }),
    );
    assert.equal(
      field(payload, "TruffleHog (verified secrets)"),
      ":rotating_light: 1 secret in the history still works. Revoke each one where it was " +
        "issued. Where each one is was posted before this message.",
    );
  });

  it("says how to find the verified secrets when that post failed", () => {
    const { payload } = message(
      run({ trufflehog: { result: "failure", verified: 1, locationsPost: "failure" } }),
    );
    assert.match(
      field(payload, "TruffleHog (verified secrets)"),
      /\n:x: Where each one is was not posted: that step failed\. Run `LOCATIONS_FILE=/,
    );
  });

  it("flags a Dependabot pull request older than a week", () => {
    const { payload } = message(
      run({ gitleaks: { result: "success", findings: 1 }, dependabot: { open: 1, oldestDays: 8 } }),
    );
    assert.equal(
      field(payload, "Dependabot queue"),
      ":warning: 1 open pull request, the oldest 8 days old.",
    );
  });

  it("says when the oldest Dependabot pull request is less than a day old", () => {
    const { payload } = message(
      run({ gitleaks: { result: "success", findings: 1 }, dependabot: { open: 1, oldestDays: 0 } }),
    );
    assert.equal(
      field(payload, "Dependabot queue"),
      ":inbox_tray: 1 open pull request, the oldest less than a day old.",
    );
  });

  it("escapes the vulnerability database's text and links only Go IDs", () => {
    const report: Report<VulnscanReport> = {
      state: "read",
      value: {
        ...(CLEAN_SOURCE.state === "read" ? CLEAN_SOURCE.value : assert.fail()),
        result: "fail",
        toFix: [
          {
            id: "<!channel>",
            module: "m",
            version: "v1",
            fixed: "",
            summary: "<https://example.invalid|x> & <!here>",
            level: "imported",
            reason: "",
          },
        ],
      },
    };
    const { payload } = message(run({ source: { result: "failure", report } }));
    const list = blockTexts(payload).find((text) => text.startsWith("*Vulnerabilities"));
    assert.equal(
      list,
      "*Vulnerabilities to fix in the source*\n" +
        "• &lt;!channel&gt; `m` `v1`, imported, no fix yet: " +
        "&lt;https://example.invalid|x&gt; &amp; &lt;!here&gt;",
    );
  });
});

describe("buildVerifiedSecretsPayload", () => {
  it("alerts with where each secret is, as written", () => {
    const payload = buildVerifiedSecretsPayload({ ...CONTEXT, branch: "release/1.x" }, [
      "• Github: internal/x_test.go, line 7, commit fedcba987654",
      "• Stripe: a <b>.go, line 2",
    ]);
    assert.equal(payload.blocks[0]?.type, "header");
    assert.deepEqual(blockTexts(payload).slice(0, 3), [
      ":rotating_light: Security alert: verified secrets in " +
        "permitio/terraform-provider-permit-io (release/1.x)",
      "*TruffleHog verified 2 secrets that still work.* Revoke each one where it was issued: " +
        "removing it from the code does not, as it stays in the history.",
      "• `Github: internal/x_test.go, line 7, commit fedcba987654`\n" +
        "• `Stripe: a &lt;b&gt;.go, line 2`",
    ]);
  });
});

describe("main", () => {
  const SCAN_ENV = {
    ...RUNNER_ENV,
    GITHUB_EVENT_NAME: "schedule",
    SLACK_NOTICE: "scan",
    PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: WEBHOOK,
    REPORTS_DOWNLOAD: "success",
    SOURCE_RESULT: "success",
    SOURCE_REPORT: SOURCE_CLEAN,
    RELEASE_RESULT: "success",
    RELEASE_REPORT: RELEASE_TO_FIX,
    RELEASE_TAG: "v1.0.4",
    SIGNATURE_RESULT: "success",
    SIGNATURE: "0",
    GITLEAKS_RESULT: "success",
    GITLEAKS_FINDINGS: "0",
    TRUFFLEHOG_RESULT: "success",
    TRUFFLEHOG_VERIFIED: "0",
    TRUFFLEHOG_LOCATIONS_POST: "",
    DEPENDABOT_ALERTS: NO_ALERTS_FILE,
    CODE_SCANNING_ALERTS: NO_ALERTS_FILE,
    DEPENDABOT_OPEN: "1",
    DEPENDABOT_OLDEST_DAYS: "2",
  };

  const CLEAN_ENV = { ...SCAN_ENV, RELEASE_REPORT: SOURCE_CLEAN };

  it("posts the alert to PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL", async () => {
    const { io, recorded } = recordingIo({
      ...SCAN_ENV,
      PERMITIO_RND_SLACK_WEBHOOK_URL: "https://x",
    });
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls[0]?.url, WEBHOOK);
    const [payload] = posted(recorded);
    assert.ok(payload?.text.startsWith(":rotating_light: Security alert: security scan"));
    assert.deepEqual(recorded.lines, ["Posted the security alert to Slack."]);
  });

  it("posts the notice", async () => {
    const { io, recorded } = recordingIo({ ...CLEAN_ENV, SOURCE_REPORT: SOURCE_ACCEPTED });
    assert.equal(await main(io), 0);
    assert.deepEqual(recorded.lines, ["Posted the security notice to Slack."]);
  });

  it("posts nothing when every part ran and found nothing", async () => {
    const { io, recorded } = recordingIo(CLEAN_ENV);
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls.length, 0);
    assert.deepEqual(recorded.lines, ["The security scan found nothing, so nothing is posted."]);
  });

  // The workflow's failures as the notify job's environment gives them, each from a run
  // that would otherwise post nothing: the post still runs, and alerts.
  const failedEnv: [string, Record<string, string>, string][] = [
    [
      "the source scan failed and left no report",
      { SOURCE_RESULT: "failure", SOURCE_REPORT: join(TESTDATA, "absent.json") },
      "a govulncheck scan of the source that left no report",
    ],
    [
      "a report is not JSON",
      { SOURCE_REPORT: join(TESTDATA, "..", "..", "security-slack.ts") },
      "a govulncheck report of the source that could not be read",
    ],
    [
      "the release job stopped before the signature check",
      { SIGNATURE_RESULT: "cancelled", SIGNATURE: "" },
      "a release signature that was not checked",
    ],
    [
      "gitleaks was cancelled before it counted",
      { GITLEAKS_RESULT: "cancelled", GITLEAKS_FINDINGS: "" },
      "a gitleaks scan that did not complete",
    ],
    [
      "TruffleHog did not complete",
      { TRUFFLEHOG_RESULT: "failure", TRUFFLEHOG_VERIFIED: "" },
      "a TruffleHog scan that did not complete",
    ],
    [
      "the Dependabot alerts were not read",
      { DEPENDABOT_ALERTS: join(TESTDATA, "absent.json") },
      "Dependabot alerts that could not be read",
    ],
    [
      "the Dependabot count failed",
      { DEPENDABOT_OPEN: "", DEPENDABOT_OLDEST_DAYS: "" },
      "a Dependabot queue that was not counted",
    ],
  ];
  for (const [what, changes, phrase] of failedEnv) {
    it(`posts an alert when ${what}`, async () => {
      const { io, recorded } = recordingIo({ ...CLEAN_ENV, ...changes });
      assert.equal(await main(io), 0);
      const [payload] = posted(recorded);
      assert.ok(payload?.text.includes(phrase), payload?.text);
      assert.equal(payload?.blocks[0]?.type, "header");
    });
  }

  it("posts that the run failed when every job failed or was cancelled", async () => {
    const absent = join(TESTDATA, "absent.json");
    const { io, recorded } = recordingIo({
      ...SCAN_ENV,
      REPORTS_DOWNLOAD: "failure",
      SOURCE_RESULT: "cancelled",
      SOURCE_REPORT: absent,
      RELEASE_RESULT: "cancelled",
      RELEASE_REPORT: absent,
      RELEASE_TAG: "",
      SIGNATURE_RESULT: "cancelled",
      SIGNATURE: "",
      GITLEAKS_RESULT: "cancelled",
      GITLEAKS_FINDINGS: "",
      TRUFFLEHOG_RESULT: "cancelled",
      TRUFFLEHOG_VERIFIED: "",
      DEPENDABOT_ALERTS: absent,
      CODE_SCANNING_ALERTS: absent,
      DEPENDABOT_OPEN: "",
      DEPENDABOT_OLDEST_DAYS: "",
    });
    assert.equal(await main(io), 0);
    const [payload] = posted(recorded);
    assert.ok(
      payload?.text.startsWith(
        ":rotating_light: Security alert: the security scan of " +
          "permitio/terraform-provider-permit-io (main) failed: ",
      ),
      payload?.text,
    );
  });

  it("fails without a webhook on a run of the upstream repository", async () => {
    const { io, recorded } = recordingIo({
      ...SCAN_ENV,
      PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: "",
    });
    assert.equal(await main(io), 1);
    assert.equal(recorded.calls.length, 0);
    assert.match(
      recorded.lines[0] ?? "",
      new RegExp(
        `^::error title=Slack not configured::PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL ` +
          "is not shared",
      ),
    );
  });

  it("skips the post with a notice without a webhook on a fork", async () => {
    const { io, recorded } = recordingIo({
      ...SCAN_ENV,
      GITHUB_REPOSITORY: "someone/terraform-provider-permit-io",
      PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: "",
    });
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls.length, 0);
    assert.match(
      recorded.lines[0] ?? "",
      new RegExp(
        `^::notice title=Slack not configured::PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL ` +
          "is not shared",
      ),
    );
  });

  it("fails when Slack refuses the post", async () => {
    const { io } = recordingIo(SCAN_ENV, [new Response("invalid_token", { status: 403 })]);
    assert.equal(await main(io), 1);
  });

  it("fails when Slack cannot be reached", async () => {
    const { io, recorded } = recordingIo(SCAN_ENV, [new TypeError("fetch failed")]);
    assert.equal(await main(io), 1);
    assert.equal(recorded.calls.length, 3);
    assert.match(recorded.lines[0] ?? "", /^::error title=Slack post failed::/);
  });

  for (const [name, value] of [
    ["SLACK_NOTICE", "weekly"],
    ["SOURCE_RESULT", "neutral"],
    ["REPORTS_DOWNLOAD", ""],
    ["SIGNATURE", "3"],
    ["SIGNATURE_RESULT", ""],
    ["GITLEAKS_FINDINGS", "three"],
    ["TRUFFLEHOG_LOCATIONS_POST", "maybe"],
    ["SOURCE_REPORT", ""],
    ["DEPENDABOT_ALERTS", ""],
  ] as const) {
    it(`exits 2 on ${name}=${JSON.stringify(value)}`, async () => {
      const { io, recorded } = recordingIo({ ...CLEAN_ENV, [name]: value });
      assert.equal(await main(io), 2);
      assert.equal(recorded.calls.length, 0);
    });
  }

  it("posts where the verified secrets are", async () => {
    const locations = await tempFile(
      "locations.txt",
      "• Github: a.go, line 1, commit 0123456789ab\n",
    );
    const { io, recorded } = recordingIo({
      ...RUNNER_ENV,
      GITHUB_EVENT_NAME: "schedule",
      SLACK_NOTICE: "verified-secrets",
      LOCATIONS_FILE: locations,
      PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: WEBHOOK,
    });
    assert.equal(await main(io), 0);
    assert.ok(posted(recorded)[0]?.text.includes("TruffleHog verified 1 secret that still works"));
  });

  it("fails to post where the verified secrets are without a webhook upstream", async () => {
    const locations = await tempFile("locations.txt", "• Github: a.go, line 1, commit 0123\n");
    const { io, recorded } = recordingIo({
      ...RUNNER_ENV,
      GITHUB_EVENT_NAME: "schedule",
      SLACK_NOTICE: "verified-secrets",
      LOCATIONS_FILE: locations,
    });
    assert.equal(await main(io), 1);
    assert.equal(recorded.calls.length, 0);
  });

  it("posts nothing when the scan wrote no location", async () => {
    const { io, recorded } = recordingIo({
      ...RUNNER_ENV,
      SLACK_NOTICE: "verified-secrets",
      LOCATIONS_FILE: join(TESTDATA, "absent.txt"),
      PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: WEBHOOK,
    });
    assert.equal(await main(io), 0);
    assert.equal(recorded.calls.length, 0);
  });
});
