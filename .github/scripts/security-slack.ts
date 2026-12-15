// Posts the Slack messages of the Security workflow (.github/workflows/security.yml) to
// the security channel, through slack.ts. `node .github/scripts/security-slack.ts`.
//
// SLACK_NOTICE picks the message:
// - scan: the scheduled or manual run's results, as an alert, a notice or nothing.
//   - An alert for a vulnerability govulncheck fails the build on, a stale accept entry, a
//     HIGH or CRITICAL Dependabot or code scanning alert, a verified secret, a release
//     signature that does not verify, or any part of the run that failed, was cancelled,
//     did not run or left a report that cannot be read: a govulncheck scan, the release
//     signature check, TruffleHog, gitleaks, its upload to code scanning, the alert
//     reads or the Dependabot count. Each such part is marked :x: with what happened.
//     When no scan produced a result, the alert says the run failed.
//   - A notice for anything else found: Dependabot and code scanning alerts below HIGH,
//     gitleaks findings to review, and vulnerabilities .github/vulnscan-accept.txt
//     accepts.
//   - Nothing only when every part ran and found nothing.
//   Either message carries each part's result, the vulnerabilities to fix and the
//   accepted ones, the HIGH and CRITICAL alerts, the open Dependabot pull requests, and
//   the repository, branch, commit and run.
// - verified-secrets: where each secret TruffleHog verified is (detector, file, line,
//   commit, never the secret). The public log leaves that out, so Slack is the only
//   place it goes.
//
// Input, through the environment:
// - SLACK_NOTICE: scan or verified-secrets.
// - PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL: the incoming webhook,
//   https://hooks.slack.com/services/...
//   When it is not set, slack.ts's runStep fails the step on a run of the upstream
//   repository, and skips the post with a notice on a fork's.
// - GITHUB_SERVER_URL, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_SHA, GITHUB_REF_NAME and
//   GITHUB_EVENT_NAME come from the runner.
// - scan:
//   - SOURCE_RESULT and RELEASE_RESULT, the result of the govulncheck jobs that scan the
//     source and the latest release's binaries; SOURCE_REPORT and RELEASE_REPORT, the
//     files `vulnscan -json` wrote there (missing when there was none to read);
//     REPORTS_DOWNLOAD, how the notify job's download of those reports ended.
//   - RELEASE_TAG, the latest release's tag the release scan read (empty when it was not
//     read); SIGNATURE_RESULT, the result of the job that checks the latest release's
//     signature, and SIGNATURE, that check's exit code: 0 verified, 1 not verified, 2 not
//     checked; empty when the job stopped before the check.
//   - GITLEAKS_RESULT, GITLEAKS_FINDINGS (the gitleaks job's finding count),
//     TRUFFLEHOG_RESULT, TRUFFLEHOG_VERIFIED (how many secrets the trufflehog job
//     verified) and TRUFFLEHOG_LOCATIONS_POST (how its post of where they are ended;
//     empty when the job did not get that far).
//   - DEPENDABOT_ALERTS and CODE_SCANNING_ALERTS, the files the notify job wrote with the
//     open alerts (missing when they could not be read).
//   - DEPENDABOT_OPEN and DEPENDABOT_OLDEST_DAYS, the open Dependabot pull requests and
//     the oldest one's age in days (dependabot-queue.sh).
//   A count is empty when its job or step stopped before it counted.
// - verified-secrets: LOCATIONS_FILE, which trufflehog-verified.sh writes.
//
// Exit codes: 0 posted, nothing to post, or no webhook on a fork (a notice); 1 Slack did
// not take the message, PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL is not a Slack webhook, or it is
// not
// set on the upstream repository; 2 an input is missing or invalid. On 1 or 2, for the
// scan's message the notify job's last step posts that the run failed, without this
// script; for where the verified secrets are, the scan's message says that post failed.

import { readFile } from "node:fs/promises";

import {
  type Block,
  codeSpan,
  contextBlock,
  ended,
  type Env,
  escapeMrkdwn,
  fitLines,
  header,
  InputError,
  type Io,
  type JobResult,
  jobResult,
  type Message,
  optionalCount,
  parseHttps,
  plural,
  processIo,
  required,
  type RunContext,
  runContext,
  runStep,
  section,
  type SlackPayload,
} from "./slack.ts";

export const SECRET_NAME = "PERMITIO_SECURITY_ALERTS_SLACK_WEBHOOK_URL";
const MAX_LIST_LINES = 10;
// A Dependabot pull request older than this many days is overdue.
const DEPENDABOT_OVERDUE_DAYS = 7;
const ACCEPT_FILE = ".github/vulnscan-accept.txt";
const GO_VULN_ID = /^GO-\d{4}-\d{4,}$/;
const GO_VULN_DB = "https://pkg.go.dev/vuln/";

// The severities a part maps its tool's levels to, worst first.
const SEVERITIES = ["CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"] as const;
export type Severity = (typeof SEVERITIES)[number];

const isSevere = (value: Severity) => value === "CRITICAL" || value === "HIGH";

function worstFirst<T extends { readonly severity: Severity }>(items: readonly T[]): T[] {
  return items.toSorted((a, b) => SEVERITIES.indexOf(a.severity) - SEVERITIES.indexOf(b.severity));
}

// ---------------------------------------------------------------------------
// Reports

/** A report a part reads: missing when its job wrote none, unreadable when it is not one. */
export type Report<T> =
  | { readonly state: "missing" }
  | { readonly state: "unreadable"; readonly reason: string }
  | { readonly state: "read"; readonly value: T };

type Json = Readonly<Record<string, unknown>>;

function object(value: unknown, what: string): Json {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    throw new InputError(`${what} is not a JSON object.`);
  }
  return value as Json;
}

function list(value: unknown, what: string): readonly unknown[] {
  if (!Array.isArray(value)) {
    throw new InputError(`${what} is not a list.`);
  }
  return value;
}

function string(value: Json, key: string, what: string): string {
  const item = value[key];
  if (typeof item !== "string") {
    throw new InputError(`${what} has no text ${key}.`);
  }
  return item;
}

function strings(value: Json, key: string, what: string): string[] {
  const items = list(value[key], `${what}.${key}`);
  if (!items.every((item) => typeof item === "string")) {
    throw new InputError(`${what} has a ${key} that is not all text.`);
  }
  return items as string[];
}

function count(value: Json, key: string, what: string): number {
  const item = value[key];
  if (typeof item !== "number" || !Number.isInteger(item) || item < 0) {
    throw new InputError(`${what} has no count ${key}.`);
  }
  return item;
}

function oneOf<T extends string>(value: Json, key: string, known: readonly T[], what: string): T {
  const item = value[key];
  const found = known.find((entry) => entry === item);
  if (found === undefined) {
    throw new InputError(`${what} has a ${key} that is not one of ${known.join(", ")}.`);
  }
  return found;
}

function isMissing(error: unknown): boolean {
  return typeof error === "object" && error !== null && "code" in error && error.code === "ENOENT";
}

/** The report at `path`, parsed: missing when there is no file, unreadable when it fails. */
export async function readReport<T>(
  path: string,
  parse: (value: unknown) => T,
): Promise<Report<T>> {
  let raw: string;
  try {
    raw = await readFile(path, "utf8");
  } catch (error) {
    if (isMissing(error)) {
      return { state: "missing" };
    }
    throw error;
  }
  try {
    return { state: "read", value: parse(JSON.parse(raw)) };
  } catch (error) {
    if (error instanceof SyntaxError) {
      return { state: "unreadable", reason: "it is not JSON" };
    }
    if (error instanceof InputError) {
      return { state: "unreadable", reason: error.message };
    }
    throw error;
  }
}

// ---------------------------------------------------------------------------
// govulncheck (internal/acctest/vulnscan -json)

const LEVELS = ["called", "imported", "required"] as const;
const SCAN_RESULTS = ["pass", "fail", "did-not-complete"] as const;
const SCAN_MODES = ["source", "binary"] as const;

export interface GoVuln {
  readonly id: string;
  readonly module: string;
  readonly version: string;
  /** The version that fixes it; "" when none is known. */
  readonly fixed: string;
  readonly summary: string;
  /** How far govulncheck traced it into the code: called, imported or required. */
  readonly level: (typeof LEVELS)[number];
  /** Why the accept file accepts it; "" for one to fix. */
  readonly reason: string;
}

export interface VulnscanReport {
  readonly mode: (typeof SCAN_MODES)[number];
  readonly result: (typeof SCAN_RESULTS)[number];
  readonly scansComplete: number;
  readonly scansTotal: number;
  /** The vulnerabilities vulnscan fails on: the build and the release fail on them too. */
  readonly toFix: readonly GoVuln[];
  readonly accepted: readonly GoVuln[];
  /** Accept entries for a vulnerability the scan no longer reports, which also fail it. */
  readonly stale: readonly string[];
  /** Why a scan did not complete. */
  readonly problems: readonly string[];
  /** govulncheck exited 3 and listed nothing vulnscan could read. */
  readonly unlisted: boolean;
}

function parseGoVuln(value: unknown, what: string): GoVuln {
  const item = object(value, what);
  const reason = item["reason"] ?? "";
  if (typeof reason !== "string") {
    throw new InputError(`${what} has a reason that is not text.`);
  }
  return {
    id: string(item, "id", what),
    module: string(item, "module", what),
    version: string(item, "version", what),
    fixed: string(item, "fixed", what),
    summary: string(item, "summary", what),
    level: oneOf(item, "level", LEVELS, what),
    reason,
  };
}

/** The report `vulnscan -json` writes; an InputError says what does not fit. */
export function parseVulnscanReport(value: unknown): VulnscanReport {
  const what = "The govulncheck report";
  const report = object(value, what);
  const result = oneOf(report, "result", SCAN_RESULTS, what);
  const exitCode = count(report, "exit_code", what);
  if (exitCode !== SCAN_RESULTS.indexOf(result)) {
    throw new InputError(`${what}'s exit code does not match its result, ${result}.`);
  }
  if (typeof report["unlisted"] !== "boolean") {
    throw new InputError(`${what} has no true or false unlisted.`);
  }
  return {
    mode: oneOf(report, "mode", SCAN_MODES, what),
    result,
    scansComplete: count(report, "scans_complete", what),
    scansTotal: count(report, "scans_total", what),
    toFix: list(report["to_fix"], `${what}.to_fix`).map((item, index) =>
      parseGoVuln(item, `to_fix[${index}]`),
    ),
    accepted: list(report["accepted"], `${what}.accepted`).map((item, index) =>
      parseGoVuln(item, `accepted[${index}]`),
    ),
    stale: strings(report, "stale", what),
    problems: strings(report, "problems", what),
    unlisted: report["unlisted"],
  };
}

// ---------------------------------------------------------------------------
// GitHub's open alerts (the notify job's alert steps)

const ALERT_SEVERITIES = ["critical", "high", "medium", "low"] as const;

export interface OpenAlert {
  readonly severity: Severity;
  /** The package (Dependabot) or the rule (code scanning). */
  readonly subject: string;
  /** The advisory (Dependabot) or the tool (code scanning). */
  readonly source: string;
  readonly url: string;
  readonly summary: string;
}

function alertSeverity(item: Json, what: string): Severity {
  const value = item["severity"];
  if (value === null) {
    return "UNKNOWN";
  }
  const found = ALERT_SEVERITIES.find((known) => known === value);
  if (found === undefined) {
    throw new InputError(
      `${what} has a severity that is not one of ${ALERT_SEVERITIES.join(", ")} or null.`,
    );
  }
  return found.toUpperCase() as Severity;
}

/** The list an alert step writes: each alert's severity (or null), subject, source, link. */
export function parseOpenAlerts(value: unknown): OpenAlert[] {
  return list(value, "The alert list").map((entry, index) => {
    const what = `alerts[${index}]`;
    const item = object(entry, what);
    return {
      severity: alertSeverity(item, what),
      subject: string(item, "subject", what),
      source: string(item, "source", what),
      url: string(item, "url", what),
      summary: string(item, "summary", what),
    };
  });
}

// ---------------------------------------------------------------------------
// The run

export interface GovulncheckPart {
  readonly result: JobResult;
  readonly report: Report<VulnscanReport>;
}

const SIGNATURES = ["verified", "not-verified", "not-checked"] as const;
type Signature = (typeof SIGNATURES)[number];

export interface ScanRun {
  readonly context: RunContext;
  /** How the notify job's download of the govulncheck reports ended. */
  readonly download: JobResult;
  readonly source: GovulncheckPart;
  readonly release: GovulncheckPart & {
    /** The latest release's tag; "" when it was not read. */
    readonly tag: string;
  };
  readonly signature: {
    readonly result: JobResult;
    /** The check's verdict; null when the job stopped before it. */
    readonly status: Signature | null;
  };
  readonly gitleaks: { readonly result: JobResult; readonly findings: number | null };
  readonly trufflehog: {
    readonly result: JobResult;
    /** How many secrets the scan verified; null when it did not count them. */
    readonly verified: number | null;
    /** How the post of where they are ended; null when the job did not get that far. */
    readonly locationsPost: JobResult | null;
  };
  readonly dependabotAlerts: Report<OpenAlert[]>;
  readonly codeScanningAlerts: Report<OpenAlert[]>;
  /** Open Dependabot pull requests, and the oldest one's age; null when not counted. */
  readonly dependabot: { readonly open: number | null; readonly oldestDays: number | null };
}

/** Whether TruffleHog's result can be trusted: a count from a scan that finished. */
function trufflehogScanned(trufflehog: ScanRun["trufflehog"]): boolean {
  const { result, verified } = trufflehog;
  return verified !== null && (result === "success" || verified > 0);
}

/**
 * Whether any scan produced a result to report: a govulncheck report, gitleaks' count or
 * TruffleHog's. When none did, the message says the run failed.
 */
export function anyScanned(run: ScanRun): boolean {
  return (
    run.source.report.state === "read" ||
    run.release.report.state === "read" ||
    run.gitleaks.findings !== null ||
    trufflehogScanned(run.trufflehog)
  );
}

function assessGovulncheck(
  part: GovulncheckPart,
  of: string,
  alerts: string[],
  notices: string[],
): void {
  const { report, result } = part;
  if (report.state === "missing") {
    alerts.push(`a govulncheck scan of ${of} that left no report`);
    return;
  }
  if (report.state === "unreadable") {
    alerts.push(`a govulncheck report of ${of} that could not be read`);
    return;
  }
  const scan = report.value;
  if (scan.result === "did-not-complete") {
    alerts.push(`a govulncheck scan of ${of} that did not complete`);
  } else if (result !== "success") {
    alerts.push(`a govulncheck job for ${of} that ${ended(result)}`);
  }
  if (scan.toFix.length > 0) {
    alerts.push(`${plural(scan.toFix.length, "vulnerability", "vulnerabilities")} to fix in ${of}`);
  } else if (scan.unlisted) {
    alerts.push(`vulnerabilities in ${of} that govulncheck did not list`);
  }
  if (scan.stale.length > 0) {
    alerts.push(plural(scan.stale.length, "stale accept entry", "stale accept entries"));
  }
  if (scan.accepted.length > 0) {
    notices.push(
      `${plural(scan.accepted.length, "accepted vulnerability", "accepted vulnerabilities")} ` +
        `in ${of}`,
    );
  }
}

function assessAlerts(
  report: Report<OpenAlert[]>,
  what: string,
  alerts: string[],
  notices: string[],
): void {
  if (report.state !== "read") {
    alerts.push(`${what} alerts that could not be read`);
    return;
  }
  const severe = report.value.filter((alert) => isSevere(alert.severity)).length;
  if (severe > 0) {
    alerts.push(plural(severe, `HIGH/CRITICAL ${what} alert`, `HIGH/CRITICAL ${what} alerts`));
  } else if (report.value.length > 0) {
    notices.push(
      `${plural(report.value.length, `open ${what} alert`, `open ${what} alerts`)}, ` +
        "none HIGH/CRITICAL",
    );
  }
}

/**
 * What the run found: the phrases that make it an alert, and those that make a notice.
 * Every part that failed, was cancelled or did not run is an alert.
 */
export function assess(run: ScanRun): { alerts: string[]; notices: string[] } {
  const alerts: string[] = [];
  const notices: string[] = [];
  assessGovulncheck(run.source, "the source", alerts, notices);
  assessGovulncheck(run.release, "the latest release", alerts, notices);

  if (run.signature.status === "not-verified") {
    alerts.push("a latest release whose signature does not verify");
  } else if (run.signature.status !== "verified") {
    alerts.push("a release signature that was not checked");
  }

  const verified = run.trufflehog.verified ?? 0;
  if (verified > 0) {
    alerts.push(plural(verified, "verified secret", "verified secrets"));
  } else if (!trufflehogScanned(run.trufflehog)) {
    alerts.push("a TruffleHog scan that did not complete");
  }

  const gitleaks = run.gitleaks.findings;
  if (gitleaks === null) {
    alerts.push("a gitleaks scan that did not complete");
  } else if (run.gitleaks.result !== "success") {
    alerts.push("a gitleaks upload to code scanning that did not finish");
  }
  if (gitleaks !== null && gitleaks > 0) {
    notices.push(`${plural(gitleaks, "gitleaks finding", "gitleaks findings")} to review`);
  }

  assessAlerts(run.dependabotAlerts, "Dependabot", alerts, notices);
  assessAlerts(run.codeScanningAlerts, "code scanning", alerts, notices);

  if (run.dependabot.open === null) {
    alerts.push("a Dependabot queue that was not counted");
  }
  return { alerts, notices };
}

// ---------------------------------------------------------------------------
// The scan's message

/** What happened to a history scan that gave no usable count, by its job's result. */
const NOT_SCANNED: Readonly<Record<JobResult, string>> = {
  success: "The job passed but gave no count, so its result is unknown.",
  failure: "Did not complete, so the history was not fully scanned.",
  cancelled: "Cancelled, so the history was not fully scanned.",
  skipped: "Did not run, so the history was not scanned.",
};

/** Why a govulncheck part has no report, from its job's result and the download step. */
function missingReportLine(part: GovulncheckPart, download: JobResult): string {
  if (part.result !== "success") {
    return `:x: No report: the job ${ended(part.result)} and left none. The run's log says why.`;
  }
  if (download !== "success") {
    return ":x: No report: the reports could not be downloaded. The run's log says why.";
  }
  return ":x: No report: the job passed but wrote none. The run's log says why.";
}

function govulncheckField(part: GovulncheckPart, download: JobResult): string {
  const { report, result } = part;
  if (report.state === "missing") {
    return `${missingReportLine(part, download)} A quiet run is not evidence of a clean scan.`;
  }
  if (report.state === "unreadable") {
    return `:x: Its report could not be read: ${escapeMrkdwn(report.reason, 200)}`;
  }
  const scan = report.value;
  const lines: string[] = [];
  if (scan.result === "did-not-complete") {
    const problem = scan.problems[0] ?? "no reason given";
    lines.push(
      `:x: Did not complete (${scan.scansComplete} of ${scan.scansTotal} scans): ` +
        `${codeSpan(problem, 200)}`,
    );
  } else if (result !== "success") {
    lines.push(`:x: The job ${ended(result)} after the scan; the run's log says why.`);
  }
  if (scan.toFix.length > 0) {
    lines.push(
      `:rotating_light: *${plural(scan.toFix.length, "vulnerability", "vulnerabilities")} ` +
        "to fix*: the build and the release fail on them.",
    );
  } else if (scan.unlisted) {
    lines.push(":rotating_light: govulncheck reported vulnerabilities it did not list.");
  } else if (scan.result !== "did-not-complete") {
    lines.push(":white_check_mark: No vulnerability to fix.");
  }
  if (scan.stale.length > 0) {
    const ids = scan.stale.map((id) => codeSpan(id)).join(", ");
    lines.push(`:x: Stale accept entries, which fail the scan: ${ids}.`);
  }
  if (scan.accepted.length > 0) {
    lines.push(
      `:information_source: ${plural(scan.accepted.length, "vulnerability", "vulnerabilities")} ` +
        `accepted in ${codeSpan(ACCEPT_FILE)}.`,
    );
  }
  return lines.join("\n");
}

function signatureField(signature: ScanRun["signature"]): string {
  switch (signature.status) {
    case "verified": {
      return ":white_check_mark: The latest release's checksums are signed by the release key.";
    }
    case "not-verified": {
      return (
        ":rotating_light: *The latest release's signature does not verify against the " +
        "release key.* Treat it as an incident, as SECURITY.md says."
      );
    }
    case "not-checked": {
      return ":x: Not checked: the release or the keys could not be read. The run's log says why.";
    }
    case null: {
      return `:x: Not checked: the job ${ended(signature.result)} before the check.`;
    }
  }
}

function trufflehogField(trufflehog: ScanRun["trufflehog"]): string {
  const verified = trufflehog.verified ?? 0;
  if (verified > 0) {
    const secrets =
      `:rotating_light: ${plural(verified, "secret", "secrets")} in the history still ` +
      `${verified === 1 ? "works" : "work"}. Revoke each one where it was issued.`;
    const post = trufflehog.locationsPost;
    if (post === "success") {
      return `${secrets} Where each one is was posted before this message.`;
    }
    return (
      `${secrets}\n:x: Where each one is was not posted: that step ` +
      `${post === null ? "did not run" : ended(post)}. Run ` +
      "`LOCATIONS_FILE=/dev/stdout .github/scripts/trufflehog-verified.sh` in a clone to see it."
    );
  }
  if (trufflehogScanned(trufflehog)) {
    return ":white_check_mark: No verified secret in the history.";
  }
  return `:x: ${NOT_SCANNED[trufflehog.result]} The run's log says why.`;
}

/**
 * The scan step sets the finding count; only the upload to code scanning runs after it,
 * so a job that failed with a count is an upload that did not finish.
 */
function gitleaksField(gitleaks: ScanRun["gitleaks"]): string {
  const { result, findings: found } = gitleaks;
  if (found === null) {
    return `:x: ${NOT_SCANNED[result]} The run's log says why.`;
  }
  if (result !== "success") {
    const what = found === 0 ? "No finding" : plural(found, "finding", "findings");
    return (
      `:x: ${what} in the history, but the upload to code scanning did not ` +
      `finish (the job ${ended(result)}), so its alerts are not up to date.`
    );
  }
  return found === 0
    ? ":white_check_mark: No finding in the history."
    : `:mag: ${plural(found, "finding", "findings")} in code scanning to review.`;
}

function alertsField(report: Report<OpenAlert[]>): string {
  if (report.state === "missing") {
    return ":x: Not read: the step that reads them failed. The run's log says why.";
  }
  if (report.state === "unreadable") {
    return `:x: Not read: ${escapeMrkdwn(report.reason, 200)}`;
  }
  const open = report.value.length;
  if (open === 0) {
    return ":white_check_mark: No open alert.";
  }
  const severe = report.value.filter((alert) => isSevere(alert.severity)).length;
  if (severe > 0) {
    const alerts = plural(open, "open alert", "open alerts");
    return `:rotating_light: *${severe} HIGH/CRITICAL* of ${alerts}.`;
  }
  return `:large_orange_diamond: ${plural(open, "open alert", "open alerts")}, none HIGH/CRITICAL.`;
}

function dependabotField(dependabot: ScanRun["dependabot"]): string {
  const { open, oldestDays } = dependabot;
  if (open === null) {
    return ":x: Not counted: dependabot-queue.sh failed. The run's log says why.";
  }
  if (open === 0) {
    return ":white_check_mark: No open pull request.";
  }
  const queue = plural(open, "open pull request", "open pull requests");
  let age = "";
  if (oldestDays === 0) {
    age = ", the oldest less than a day old";
  } else if (oldestDays !== null) {
    age = `, the oldest ${plural(oldestDays, "day", "days")} old`;
  }
  const overdue = oldestDays !== null && oldestDays > DEPENDABOT_OVERDUE_DAYS;
  return `${overdue ? ":warning:" : ":inbox_tray:"} ${queue}${age}.`;
}

/** A vulnerability ID as a link to its page in the Go vulnerability database. */
function vulnLink(id: string): string {
  return GO_VULN_ID.test(id) ? `<${GO_VULN_DB}${id}|${id}>` : escapeMrkdwn(id);
}

function vulnLine(vuln: GoVuln): string {
  const fix = vuln.fixed === "" ? "no fix yet" : `fixed in ${codeSpan(vuln.fixed)}`;
  return (
    `• ${vulnLink(vuln.id)} ${codeSpan(vuln.module)} ${codeSpan(vuln.version)}, ${vuln.level}, ` +
    `${fix}: ${escapeMrkdwn(vuln.summary, 150)}`
  );
}

function acceptedLine(vuln: GoVuln, of: string): string {
  return (
    `• ${vulnLink(vuln.id)} ${codeSpan(vuln.module)} ${codeSpan(vuln.version)} in ${of}, ` +
    `${vuln.level}: ${escapeMrkdwn(vuln.reason, 200)}`
  );
}

/** A link only to the repository's own alert pages. */
function alertLink(alert: OpenAlert, repoUrl: string, label: string): string {
  const url = parseHttps(alert.url);
  const ours =
    url !== null && url.href === alert.url && alert.url.startsWith(`${repoUrl}/security/`);
  return ours && !/[\s<>|]/.test(alert.url) ? `<${alert.url}|${label}>` : label;
}

function alertLine(alert: OpenAlert, repoUrl: string): string {
  return (
    `• *${alert.severity}* ${codeSpan(alert.subject)} ` +
    `${alertLink(alert, repoUrl, escapeMrkdwn(alert.source))}: ${escapeMrkdwn(alert.summary, 150)}`
  );
}

/** The sections that list what a scan found: the vulnerabilities, alerts and waivers. */
function findingSections(run: ScanRun): Block[] {
  const blocks: Block[] = [];
  const parts = [
    { part: run.source, of: "the source" },
    { part: run.release, of: "the latest release" },
  ];
  for (const { part, of } of parts) {
    if (part.report.state === "read" && part.report.value.toFix.length > 0) {
      const lines = part.report.value.toFix.map(vulnLine);
      blocks.push(section(`*Vulnerabilities to fix in ${of}*\n${fitLines(lines, MAX_LIST_LINES)}`));
    }
  }
  const alertLists = [
    { report: run.dependabotAlerts, title: "Dependabot alerts" },
    { report: run.codeScanningAlerts, title: "Code scanning alerts" },
  ];
  for (const { report, title } of alertLists) {
    if (report.state !== "read" || report.value.length === 0) {
      continue;
    }
    // Only the HIGH/CRITICAL alerts, when there are any: they are what to fix first, and
    // a long list would hide them.
    const severe = report.value.filter((alert) => isSevere(alert.severity));
    const shown = worstFirst(severe.length > 0 ? severe : report.value);
    const heading = severe.length > 0 ? `*HIGH/CRITICAL ${title}*` : `*Open ${title}*`;
    const lines = shown.map((alert) => alertLine(alert, run.context.repoUrl));
    blocks.push(section(`${heading}\n${fitLines(lines, MAX_LIST_LINES)}`));
  }
  const accepted = parts.flatMap(({ part, of }) =>
    part.report.state === "read"
      ? part.report.value.accepted.map((vuln) => acceptedLine(vuln, of))
      : [],
  );
  if (accepted.length > 0) {
    blocks.push(
      section(`*Accepted* (${codeSpan(ACCEPT_FILE)})\n${fitLines(accepted, MAX_LIST_LINES)}`),
    );
  }
  return blocks;
}

export type Level = "alert" | "notice";

/**
 * The scan's message: an alert, a notice, or null when every part ran and found nothing.
 * The alert opens with a header, :rotating_light: and "Security alert"; the notice with a
 * line, :information_source: and "Security notice". When no scan produced a result, the
 * alert's header says the scan failed.
 */
export function buildScanMessage(
  run: ScanRun,
): { readonly level: Level; readonly payload: SlackPayload } | null {
  const { alerts, notices } = assess(run);
  if (alerts.length === 0 && notices.length === 0) {
    return null;
  }
  const isAlert = alerts.length > 0;
  const failed = !anyScanned(run);
  const summary = [...alerts, ...notices].join("; ");
  const scanned = `${run.context.repo} (${run.context.branch})`;
  const scannedMrkdwn = `${escapeMrkdwn(run.context.repo)} (${escapeMrkdwn(run.context.branch)})`;
  let opening: Block[];
  let text: string;
  if (failed) {
    opening = [
      header(`:rotating_light: Security alert: the security scan of ${scanned} failed`),
      section(
        `*<${run.context.runUrl}|The run> failed: no scan produced a result*, so nothing is ` +
          `known about the code, the release or the history this time: ${summary}.`,
      ),
    ];
    text =
      `:rotating_light: Security alert: the security scan of ${scannedMrkdwn} failed: ` +
      `${summary}.`;
  } else if (isAlert) {
    opening = [
      header(`:rotating_light: Security alert: ${scanned}`),
      section(`*Security scan*: ${summary}.`),
    ];
    text = `:rotating_light: Security alert: security scan of ${scannedMrkdwn}: ${summary}.`;
  } else {
    opening = [
      section(
        `:information_source: *Security notice: security scan of ${scannedMrkdwn}*: ${summary}.`,
      ),
    ];
    text = `:information_source: Security notice: security scan of ${scannedMrkdwn}: ${summary}.`;
  }
  const tag = run.release.tag === "" ? "" : ` ${codeSpan(run.release.tag)}`;
  const fields = [
    `*govulncheck (source)*\n${govulncheckField(run.source, run.download)}`,
    `*govulncheck (latest release${tag})*\n${govulncheckField(run.release, run.download)}`,
    `*Release signature*\n${signatureField(run.signature)}`,
    `*TruffleHog (verified secrets)*\n${trufflehogField(run.trufflehog)}`,
    `*gitleaks (whole history)*\n${gitleaksField(run.gitleaks)}`,
    `*Dependabot alerts*\n${alertsField(run.dependabotAlerts)}`,
    `*Code scanning alerts*\n${alertsField(run.codeScanningAlerts)}`,
    `*Dependabot queue*\n${dependabotField(run.dependabot)}`,
  ];
  const blocks: Block[] = [
    ...opening,
    { type: "section", fields: fields.map((field) => ({ type: "mrkdwn", text: field })) },
    ...findingSections(run),
    contextBlock(run.context),
  ];
  return {
    level: isAlert ? "alert" : "notice",
    payload: { text, blocks, unfurl_links: false, unfurl_media: false },
  };
}

// ---------------------------------------------------------------------------
// The verified secrets

export function buildVerifiedSecretsPayload(
  context: RunContext,
  locations: readonly string[],
): SlackPayload {
  const scanned = `${context.repo} (${context.branch})`;
  const secrets = plural(locations.length, "secret that still works", "secrets that still work");
  // A location line names its detector, file, line and commit; a file name is untrusted.
  const lines = locations.map((line) => `• ${codeSpan(line.replace(/^•\s*/, ""), 300)}`);
  return {
    text:
      `:rotating_light: Security alert: TruffleHog verified ${secrets} in ` +
      `${escapeMrkdwn(context.repo)} (${escapeMrkdwn(context.branch)}). Revoke each one ` +
      "where it was issued.",
    blocks: [
      header(`:rotating_light: Security alert: verified secrets in ${scanned}`),
      section(
        `*TruffleHog verified ${secrets}.* Revoke each one where it was issued: removing ` +
          "it from the code does not, as it stays in the history.",
      ),
      section(fitLines(lines, 20)),
      contextBlock(context),
    ],
    unfurl_links: false,
    unfurl_media: false,
  };
}

// ---------------------------------------------------------------------------
// The step

const SIGNATURE_CODES: Readonly<Record<string, Signature>> = {
  "0": "verified",
  "1": "not-verified",
  "2": "not-checked",
};

function readSignature(env: Env): Signature | null {
  const value = env["SIGNATURE"] ?? "";
  if (value === "") {
    return null;
  }
  const signature = SIGNATURE_CODES[value];
  if (signature === undefined) {
    throw new InputError(`SIGNATURE is "${value}", not 0, 1, 2 or empty.`);
  }
  return signature;
}

async function scanRun(env: Env, context: RunContext): Promise<ScanRun> {
  return {
    context,
    download: jobResult(env, "REPORTS_DOWNLOAD"),
    source: {
      result: jobResult(env, "SOURCE_RESULT"),
      report: await readReport(required(env, "SOURCE_REPORT"), parseVulnscanReport),
    },
    release: {
      result: jobResult(env, "RELEASE_RESULT"),
      report: await readReport(required(env, "RELEASE_REPORT"), parseVulnscanReport),
      tag: env["RELEASE_TAG"] ?? "",
    },
    signature: { result: jobResult(env, "SIGNATURE_RESULT"), status: readSignature(env) },
    gitleaks: {
      result: jobResult(env, "GITLEAKS_RESULT"),
      findings: optionalCount(env, "GITLEAKS_FINDINGS"),
    },
    trufflehog: {
      result: jobResult(env, "TRUFFLEHOG_RESULT"),
      verified: optionalCount(env, "TRUFFLEHOG_VERIFIED"),
      locationsPost:
        (env["TRUFFLEHOG_LOCATIONS_POST"] ?? "") === ""
          ? null
          : jobResult(env, "TRUFFLEHOG_LOCATIONS_POST"),
    },
    dependabotAlerts: await readReport(required(env, "DEPENDABOT_ALERTS"), parseOpenAlerts),
    codeScanningAlerts: await readReport(required(env, "CODE_SCANNING_ALERTS"), parseOpenAlerts),
    dependabot: {
      open: optionalCount(env, "DEPENDABOT_OPEN"),
      oldestDays: optionalCount(env, "DEPENDABOT_OLDEST_DAYS"),
    },
  };
}

async function readLocations(path: string): Promise<string[]> {
  try {
    const content = await readFile(path, "utf8");
    return content.split("\n").filter((line) => line.trim() !== "");
  } catch (error) {
    if (isMissing(error)) {
      return [];
    }
    throw error;
  }
}

const NOTICES = ["scan", "verified-secrets"] as const;

async function build(env: Env): Promise<Message | { readonly nothing: string }> {
  const notice = NOTICES.find((known) => known === env["SLACK_NOTICE"]);
  if (notice === undefined) {
    throw new InputError(`SLACK_NOTICE is not one of ${NOTICES.join(", ")}.`);
  }
  const context = runContext(env);
  if (notice === "scan") {
    const message = buildScanMessage(await scanRun(env, context));
    if (message === null) {
      return { nothing: "The security scan found nothing, so nothing is posted." };
    }
    return {
      payload: message.payload,
      what: `the security ${message.level}`,
      secretName: SECRET_NAME,
      notConfigured:
        `${SECRET_NAME} is not shared with this repository, so the security scan's results ` +
        "were not posted. Share the organization secret with this repository to post them.",
    };
  }
  const locations = await readLocations(required(env, "LOCATIONS_FILE"));
  if (locations.length === 0) {
    return { nothing: "The scan wrote no location of a verified secret, so nothing is posted." };
  }
  return {
    payload: buildVerifiedSecretsPayload(context, locations),
    what: "where the verified secrets are",
    secretName: SECRET_NAME,
    notConfigured:
      `${SECRET_NAME} is not shared with this repository, so where each verified secret is ` +
      "was not posted. Run LOCATIONS_FILE=/dev/stdout .github/scripts/trufflehog-verified.sh " +
      "in a clone to see it.",
  };
}

/** Builds the message SLACK_NOTICE names and posts it. Returns the exit code. */
export async function main(io: Io): Promise<number> {
  return runStep(io, () => build(io.env));
}

if (import.meta.main) {
  process.exitCode = await main(processIo());
}
