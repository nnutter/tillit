import {
  App,
  applyDocumentTheme,
  applyHostStyleVariables,
} from "@modelcontextprotocol/ext-apps";
import "./styles.css";
import type {
  ActionResultPayload,
  CommitDetailPayload,
  Evidence,
  Failure,
  PullRequest,
  RepoOption,
  StatusCommit,
  StatusPayload,
  TierOutcome,
} from "./types";

const POLL_INTERVAL_MS = 2000;

interface UIState {
  status: StatusPayload | null;
  detail: CommitDetailPayload | null;
  selectedCommit: string;
  showHashes: boolean;
  autoRefresh: boolean;
  autoRefreshInitialized: boolean;
  showCustomRepo: boolean;
  customRepoInput: string;
  loading: boolean;
  detailLoading: boolean;
  busyAction: string;
  confirmAction: "" | "merge" | "squash" | "stop-daemon";
  notice: { kind: "info" | "warning" | "error"; text: string } | null;
  inFlight: boolean;
  detailInFlight: boolean;
  lastUpdated: string;
}

const state: UIState = {
  status: null,
  detail: null,
  selectedCommit: "",
  showHashes: false,
  autoRefresh: false,
  autoRefreshInitialized: false,
  showCustomRepo: false,
  customRepoInput: "",
  loading: true,
  detailLoading: false,
  busyAction: "",
  confirmAction: "",
  notice: null,
  inFlight: false,
  detailInFlight: false,
  lastUpdated: "",
};

const app = new App({ name: "Tillit Status", version: "0.1.0" }, {});
const root = document.getElementById("root") as HTMLElement;
let pollTimer: number | null = null;

function esc(value: string | undefined | null): string {
  return String(value ?? "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function shortHash(hash: string | undefined): string {
  if (!hash) return "";
  return hash.length <= 7 ? hash : hash.slice(0, 7);
}

function repoLabel(path: string, branch?: string): string {
  const clean = path.replace(/\/+$/, "");
  const parts = clean.split("/").filter(Boolean);
  const name = parts.length >= 2 ? `${parts[parts.length - 2]}/${parts[parts.length - 1]}` : clean;
  const leaf = parts[parts.length - 1] ?? clean;
  if (branch && branch !== leaf) {
    return `${name} (${branch})`;
  }
  return name;
}

function isPanelSurface(): boolean {
  if (state.status?.surface === "panel") return true;
  if (state.status?.surface === "card") return false;
  const dims = app.getHostContext()?.containerDimensions;
  if (!dims) return true;
  return !("maxHeight" in dims && dims.maxHeight);
}

function hasCapability(name: "message" | "updateModelContext" | "openLinks" | "serverTools"): boolean {
  const caps = app.getHostCapabilities();
  if (!caps) return false;
  return Boolean(caps[name]);
}

function circleSvg(kind: "running" | "pending" | "skipped"): string {
  if (kind === "running") {
    return `<svg class="sym-svg" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="4.2" fill="currentColor"/></svg>`;
  }
  if (kind === "skipped") {
    return `<svg class="sym-svg" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="4.2" fill="none" stroke="currentColor" stroke-width="1.5"/><line x1="3" y1="9" x2="9" y2="3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`;
  }
  return `<svg class="sym-svg" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="4.2" fill="none" stroke="currentColor" stroke-width="1.5"/></svg>`;
}

const RUNNING_ICON = circleSvg("running");
const PENDING_ICON = circleSvg("pending");
const SKIPPED_ICON = circleSvg("skipped");

function validationSymbol(v: string): { glyph: string; cls: string; label: string } {
  switch (v) {
    case "passed":
      return { glyph: "✓", cls: "sym-passed", label: "passed" };
    case "failed":
      return { glyph: "✗", cls: "sym-failed", label: "failed" };
    case "running":
      return { glyph: RUNNING_ICON, cls: "sym-running pulse", label: "running" };
    case "error":
      return { glyph: "!", cls: "sym-error", label: "error" };
    case "skipped":
      return { glyph: SKIPPED_ICON, cls: "sym-skipped", label: "skipped" };
    default:
      return { glyph: PENDING_ICON, cls: "sym-pending", label: v || "pending" };
  }
}

function verificationSymbol(v: string): { glyph: string; cls: string; label: string } {
  switch (v) {
    case "verified":
      return { glyph: "✓", cls: "sym-verified", label: "verified" };
    case "rejected":
      return { glyph: "✗", cls: "sym-rejected", label: "rejected" };
    case "bypassed":
      return { glyph: SKIPPED_ICON, cls: "sym-bypassed", label: "bypassed" };
    case "skipped":
      return { glyph: SKIPPED_ICON, cls: "sym-skipped", label: "skipped" };
    case "error":
      return { glyph: "!", cls: "sym-error", label: "error" };
    default:
      return { glyph: PENDING_ICON, cls: "sym-pending", label: v || "pending" };
  }
}

function identitySymbol(v: string, isBase?: boolean): { glyph: string; cls: string; label: string } {
  if (isBase) return { glyph: "═", cls: "sym-base", label: "base" };
  switch (v) {
    case "ok":
      return { glyph: "✓", cls: "sym-ok", label: "up to date" };
    case "new":
      return { glyph: "+", cls: "sym-new", label: "new" };
    case "stale":
      return { glyph: "~", cls: "sym-stale", label: "stale" };
    default:
      return { glyph: "—", cls: "sym-na", label: "not applicable" };
  }
}

function daemonBadge(daemon: string, pid?: number, needsRestart?: boolean): string {
  let cls = "badge";
  if (daemon === "running") cls = "badge success";
  else if (daemon === "auto-paused") cls = "badge warning";
  const pidText = pid && pid > 0 ? ` · PID ${pid}` : "";
  const restartText = needsRestart ? " · restart" : "";
  const pulse = daemon === "running" ? " pulse" : "";
  return `<span class="${cls}"><span class="dot${pulse}"></span>${esc(daemon || "stopped")}${esc(pidText)}${esc(restartText)}</span>`;
}

function prBadge(pr: PullRequest | undefined): string {
  if (!pr) return "";
  if (pr.number <= 0) {
    if (pr.unavailable) {
      return `<span class="badge warning" title="${esc(pr.unavailable)}">PR unavailable</span>`;
    }
    return pr.in_sync ? `<span class="badge">PR: none</span>` : "";
  }
  let cls = "badge";
  if (pr.ready_to_merge) cls = "badge success";
  else if (pr.checks === "failing") cls = "badge danger";
  else if (pr.checks === "pending") cls = "badge warning";
  else if (pr.state === "merged") cls = "badge info";

  const parts = [`#${pr.number} ${pr.state}`];
  if (pr.checks) parts.push(`checks ${pr.checks}`);
  if (pr.ready_to_merge) parts.push("ready");
  if (!pr.in_sync && pr.state !== "merged") parts.push("not pushed");
  const label = esc(parts.join(" · "));

  if (pr.url && hasCapability("openLinks")) {
    return `<button type="button" class="${cls} badge-link" data-action="open-pr" data-url="${esc(pr.url)}" title="Open PR #${pr.number}">${label} ↗</button>`;
  }
  return `<span class="${cls}">${label}</span>`;
}

function renderRepoSelect(repos: RepoOption[], currentRepo: string): string {
  const options = [...repos];
  if (currentRepo && !options.some((r) => r.path === currentRepo)) {
    options.unshift({ path: currentRepo, current: true });
  }
  if (options.length === 0) return "";
  const optsHtml = options
    .map((r) => {
      const selected = r.path === currentRepo || (!currentRepo && r.current);
      const label = repoLabel(r.path, r.branch);
      return `<option value="${esc(r.path)}"${selected ? " selected" : ""} title="${esc(r.path)}">${esc(label)}</option>`;
    })
    .join("");
  return `<select id="repo-select" aria-label="Worktree">${optsHtml}</select>`;
}

function renderSummary(triggers: string[]): string {
  const report = state.status?.report;
  if (!report) return "";
  const va = report.summary?.validation ?? {};
  const ve = report.summary?.verification ?? {};
  const vaParts = [
    `<span class="text-success">${va.passed ?? 0} passed</span>`,
    `<span class="${(va.failed ?? 0) > 0 ? "text-danger" : "text-muted"}">${va.failed ?? 0} failed</span>`,
    `<span class="${(va.running ?? 0) > 0 ? "text-info" : "text-muted"}">${va.running ?? 0} running</span>`,
    `<span class="text-muted">${va.pending ?? 0} pending</span>`,
  ];
  if ((va.skipped ?? 0) > 0) vaParts.push(`<span class="text-muted">${va.skipped} skipped</span>`);
  if ((va.error ?? 0) > 0) vaParts.push(`<span class="text-danger">${va.error} error</span>`);

  const veParts = [
    `<span class="text-success">${ve.verified ?? 0} verified</span>`,
    `<span class="${(ve.rejected ?? 0) > 0 ? "text-danger" : "text-muted"}">${ve.rejected ?? 0} rejected</span>`,
    `<span class="text-muted">${ve.bypassed ?? 0} bypassed</span>`,
  ];
  if ((ve.skipped ?? 0) > 0) veParts.push(`<span class="text-muted">${ve.skipped} skipped</span>`);
  if ((ve.pending ?? 0) > 0) veParts.push(`<span class="text-muted">${ve.pending} pending</span>`);
  if ((ve.error ?? 0) > 0) veParts.push(`<span class="text-danger">${ve.error} error</span>`);

  const triggerText = triggers.length > 0 ? triggers.join(", ") : "unavailable";
  return `
    <div class="summary">
      <div class="summary-group"><span class="summary-label">Validation:</span>${vaParts.join(" · ")}</div>
      <div class="summary-group"><span class="summary-label">Verification:</span>${veParts.join(" · ")}</div>
      <div class="toolbar-spacer"></div>
      <span class="text-muted">Triggers: ${esc(triggerText)}</span>
      <button type="button" class="btn-xs${state.showHashes ? " active" : ""}" data-action="toggle-hashes">${state.showHashes ? "IDs" : "Hashes"}</button>
    </div>
  `;
}

function triggerHeader(t: string): string {
  switch (t) {
    case "change":
      return "Chg";
    case "code":
      return "Code";
    case "commits":
      return "Cmt";
    default:
      return t;
  }
}

function triggerValue(c: StatusCommit, t: string): string {
  switch (t) {
    case "change":
      return c.change;
    case "code":
      return c.code;
    case "commits":
      return c.commits;
    default:
      return "";
  }
}

function renderTierCells(commit: StatusCommit, tiers: number[]): string {
  if (tiers.length === 0) {
    const sym = validationSymbol(commit.validation);
    return `<td class="col-icon" title="Validation: ${esc(sym.label)}"><span class="sym ${sym.cls}">${sym.glyph}</span></td>`;
  }
  return tiers
    .map((tierNum) => {
      const outcome = commit.tiers?.find((t) => t.tier === tierNum);
      if (!outcome) {
        return `<td class="col-icon" title="Tier ${tierNum}: n/a"><span class="sym sym-na">—</span></td>`;
      }
      const sym = validationSymbol(outcome.validation);
      return `<td class="col-icon" title="Tier ${tierNum}: ${esc(sym.label)}"><span class="sym ${sym.cls}">${sym.glyph}</span></td>`;
    })
    .join("");
}

function renderTable(commits: StatusCommit[], tiers: number[], triggers: string[]): string {
  if (commits.length === 0) {
    return `<div class="table-wrap"><div class="empty">No commits selected for this branch.</div></div>`;
  }
  const vaHeaders = tiers.length === 0
    ? `<th class="col-icon" title="Validation">Va</th>`
    : tiers.map((t) => `<th class="col-icon" title="Validation tier ${t}">T${t}</th>`).join("");
  const trigHeaders = triggers.map((t) => `<th class="col-icon" title="Trigger: ${esc(t)}">${esc(triggerHeader(t))}</th>`).join("");

  const rows = commits
    .map((c) => {
      const selected = c.commit === state.selectedCommit ? "selected" : "";
      const idText = state.showHashes ? shortHash(c.commit) : c.id || shortHash(c.commit);
      const fixupHtml = c.fixups && c.fixups > 0 ? `<span class="fixup-pill" title="${c.fixups} fixup commit(s)">+${c.fixups}</span>` : "";
      const baseHtml = c.base ? `<span class="base-pill">base</span>` : "";
      const veSym = verificationSymbol(c.verification?.status || "pending");
      const veTitle = c.verification?.reason ? `${veSym.label}: ${c.verification.reason}` : c.verification?.error || veSym.label;
      const trigCells = triggers
        .map((t) => {
          const sym = identitySymbol(triggerValue(c, t), c.base);
          return `<td class="col-icon" title="${esc(triggerHeader(t))}: ${esc(sym.label)}"><span class="sym ${sym.cls}">${sym.glyph}</span></td>`;
        })
        .join("");
      return `
        <tr class="${selected}" data-commit="${esc(c.commit)}" tabindex="0">
          <td class="col-id mono" title="${esc(c.commit)}">${esc(idText)}${fixupHtml}${baseHtml}</td>
          ${renderTierCells(c, tiers)}
          <td class="col-icon" title="Verification: ${esc(veTitle)}"><span class="sym ${veSym.cls}">${veSym.glyph}</span></td>
          ${trigCells}
          <td class="col-subject" title="${esc(c.subject)}">${esc(c.subject)}</td>
        </tr>
      `;
    })
    .join("");

  return `
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>${state.showHashes ? "Hash" : "ID"}</th>
            ${vaHeaders}
            <th class="col-icon" title="Verification">Ve</th>
            ${trigHeaders}
            <th>Subject</th>
          </tr>
        </thead>
        <tbody>${rows}</tbody>
      </table>
    </div>
  `;
}

function renderEvidence(ev: Evidence | undefined): string {
  if (!ev) return "";
  const cmd = ev.command?.length ? `<div class="detail-sub mono">$ ${esc(ev.command.join(" "))}</div>` : "";
  const failures = ev.failures ?? [];
  if (failures.length === 0) {
    const out = ev.output ? `<pre class="log">${esc(ev.output)}</pre>` : `<div class="detail-sub">No output recorded.</div>`;
    const trunc = ev.output_truncated ? `<div class="detail-sub">(output truncated)</div>` : "";
    return `${cmd}${out}${trunc}`;
  }
  const failHtml = failures
    .map((f: Failure) => {
      const titleParts = [f.kind, f.package, f.test].filter(Boolean).join(" · ");
      const repros = (f.reproductions ?? [])
        .map((r) => `<div class="repro-item">Rerun (${esc(r.validation)}): <span class="mono">${esc(r.command.join(" "))}</span></div>`)
        .join("");
      const trunc = f.output_truncated ? `<div class="detail-sub">(failure output truncated)</div>` : "";
      return `
        <div class="failure-block">
          ${titleParts ? `<div class="failure-title">${esc(titleParts)}</div>` : ""}
          ${f.output ? `<pre class="log">${esc(f.output)}</pre>` : ""}
          ${trunc}
          ${repros ? `<div class="repro-list">${repros}</div>` : ""}
        </div>
      `;
    })
    .join("");
  const trunc = ev.output_truncated ? `<div class="detail-sub">(command transcript truncated)</div>` : "";
  return `${cmd}${failHtml}${trunc}`;
}

function renderTierDetails(tiers: TierOutcome[]): string {
  return tiers
    .map((t) => {
      const sym = validationSymbol(t.validation);
      return `
        <div class="tier-block">
          <div><span class="sym ${sym.cls}">${sym.glyph}</span> <strong>Tier ${t.tier}</strong> <span class="detail-sub">${esc(t.validation)}${t.tested_tip ? ` · tested ${esc(shortHash(t.tested_tip))}` : ""}</span></div>
          ${t.error ? `<div class="text-danger">${esc(t.error)}</div>` : ""}
          ${renderEvidence(t.evidence)}
        </div>
      `;
    })
    .join("");
}

function renderDetail(): string {
  if (!state.selectedCommit) return "";
  if (state.detailLoading && !state.detail) {
    return `<div class="detail"><div class="detail-sub">Loading commit detail…</div></div>`;
  }
  const d = state.detail;
  if (!d) return "";
  const sym = validationSymbol(d.validation);
  const canMsg = hasCapability("message");
  const canCtx = hasCapability("updateModelContext");
  const hasFailureInfo = Boolean(d.error || d.evidence?.failures?.length || d.validation === "failed" || d.validation === "error");

  let bodyHtml = "";
  if (d.action_error) {
    bodyHtml += `<div class="banner error">${esc(d.action_error)}</div>`;
  }
  if (d.error) {
    bodyHtml += `<div class="text-danger">${esc(d.error)}</div>`;
  }
  if (d.note) {
    bodyHtml += `<div class="banner warning">${esc(d.note)}</div>`;
  }
  if (d.validation === "running") {
    const live = d.live_log;
    const text = live?.output ? live.output : "Waiting for validation output…";
    bodyHtml += `<div class="detail-sub">Live validation output${live?.truncated ? " (truncated)" : ""}</div><pre class="log">${esc(text)}</pre>`;
  } else if (d.tiers && d.tiers.length > 1) {
    bodyHtml += renderTierDetails(d.tiers);
  } else if (d.evidence) {
    bodyHtml += renderEvidence(d.evidence);
  } else {
    bodyHtml += `<div class="detail-sub">No feedback recorded for this commit.</div>`;
  }

  const veStatus = d.verification?.status || "pending";
  const veExtra = d.verification?.error || d.verification?.reason || "";
  const veLine = `<div class="detail-sub">Verification: <strong>${esc(veStatus)}</strong>${veExtra ? ` — ${esc(veExtra)}` : ""}</div>`;

  return `
    <div class="detail">
      <div class="detail-header">
        <div>
          <h3 class="detail-title"><span class="sym ${sym.cls}">${sym.glyph}</span> ${esc(d.subject)}${d.base ? ` <span class="base-pill">base</span>` : ""}</h3>
          <div class="detail-sub mono">${esc(d.commit)}${d.tested_tip && d.tested_tip !== d.commit ? ` · tested tip ${esc(shortHash(d.tested_tip))}` : ""}</div>
          ${veLine}
        </div>
        <button type="button" class="btn-xs" data-action="close-detail" aria-label="Close detail">✕</button>
      </div>
      <div class="detail-actions">
        <button type="button" class="btn-xs" data-action="retry-commit" data-commit="${esc(d.commit)}" ${state.busyAction || d.validation === "running" ? "disabled" : ""}>Retry</button>
        <button type="button" class="btn-xs" data-action="skip-commit" data-commit="${esc(d.commit)}" ${state.busyAction ? "disabled" : ""}>Skip</button>
        ${canMsg && hasFailureInfo ? `<button type="button" class="btn-xs primary" data-action="ask-fix">Ask Agent to Fix</button>` : ""}
        ${canCtx && hasFailureInfo ? `<button type="button" class="btn-xs" data-action="attach-context">Attach Failure</button>` : ""}
      </div>
      ${bodyHtml}
    </div>
  `;
}

function renderBranchActions(): string {
  const s = state.status;
  if (!s) return "";
  const parts: string[] = [];
  if (s.has_failed) {
    parts.push(`<button type="button" class="danger" data-action="retry-failed" ${state.busyAction ? "disabled" : ""}>Retry Failed</button>`);
  }
  const pr = s.report?.pull_request;
  if (pr?.ready_to_merge) {
    if (state.confirmAction === "merge") {
      parts.push(`<button type="button" class="success" data-action="confirm-merge" ${state.busyAction ? "disabled" : ""}>Confirm Merge #${pr.number}?</button>`);
      parts.push(`<button type="button" data-action="cancel-confirm">Cancel</button>`);
    } else {
      parts.push(`<button type="button" class="success" data-action="ask-merge" ${state.busyAction ? "disabled" : ""}>Merge PR</button>`);
    }
  }
  if (s.can_squash) {
    if (state.confirmAction === "squash") {
      parts.push(`<button type="button" class="primary" data-action="confirm-squash" ${state.busyAction ? "disabled" : ""}>Confirm Squash?</button>`);
      parts.push(`<button type="button" data-action="cancel-confirm">Cancel</button>`);
    } else {
      parts.push(`<button type="button" data-action="ask-squash" ${state.busyAction ? "disabled" : ""}>Squash Fixups</button>`);
    }
  }
  const daemonState = s.report?.daemon;
  const daemonRunning = daemonState === "running" || daemonState === "auto-paused";
  const daemonStopped = Boolean(s.report) && daemonState === "stopped";
  if (daemonStopped) {
    parts.push(`<button type="button" class="primary" data-action="start-daemon" ${state.busyAction ? "disabled" : ""}>Start Daemon</button>`);
  } else if (daemonRunning) {
    if (state.confirmAction === "stop-daemon") {
      parts.push(`<button type="button" class="danger" data-action="confirm-stop-daemon" ${state.busyAction ? "disabled" : ""}>Confirm Stop?</button>`);
      parts.push(`<button type="button" data-action="cancel-confirm">Cancel</button>`);
    } else {
      parts.push(`<button type="button" class="danger" data-action="ask-stop-daemon" ${state.busyAction ? "disabled" : ""}>Stop Daemon</button>`);
    }
  }
  return parts.join("");
}

function logoSvg(): string {
  return `<svg class="logo" viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <rect x="3" y="3" width="18" height="18" rx="5" stroke="currentColor" stroke-width="2"/>
    <path d="M8 12.5l2.6 2.6L16.5 9" stroke="var(--fg-success)" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"/>
  </svg>`;
}

let lastDetailSignature = "";
let shellMounted = false;

function ensureShell(): { appEl: HTMLElement; statusMain: HTMLElement; detailRegion: HTMLElement; statusFooter: HTMLElement } {
  const panel = isPanelSurface();
  if (!shellMounted) {
    root.innerHTML = `
      <div class="app ${panel ? "surface-panel" : "surface-card"}">
        <div id="status-main"></div>
        <div id="detail-region"></div>
        <div id="status-footer" class="footer-meta"></div>
      </div>
    `;
    shellMounted = true;
  }
  const appEl = root.querySelector<HTMLElement>(".app")!;
  appEl.classList.toggle("surface-panel", panel);
  appEl.classList.toggle("surface-card", !panel);
  return {
    appEl,
    statusMain: document.getElementById("status-main")!,
    detailRegion: document.getElementById("detail-region")!,
    statusFooter: document.getElementById("status-footer")!,
  };
}

function renderStatus(): void {
  const { appEl, statusMain, statusFooter } = ensureShell();
  const appScrollTop = appEl.scrollTop;
  const appScrollLeft = appEl.scrollLeft;
  const prevTableWrap = statusMain.querySelector<HTMLElement>(".table-wrap");
  const tableScrollTop = prevTableWrap?.scrollTop ?? 0;
  const tableScrollLeft = prevTableWrap?.scrollLeft ?? 0;

  const s = state.status;
  const report = s?.report;
  const triggers = s?.triggers ?? ["change", "code", "commits"];
  const tiers = s?.tiers ?? [];
  const commits = report?.commits ?? [];

  const metaParts: string[] = [];
  if (report?.branch) metaParts.push(`<span>Branch: <strong>${esc(report.branch)}</strong></span>`);
  if (report?.boundary && report?.tip) {
    metaParts.push(`<span class="mono">${esc(shortHash(report.boundary))}..${esc(shortHash(report.tip))}</span>`);
  }

  let bodyHtml = "";
  if (state.loading && !s) {
    bodyHtml = `<div class="empty">Loading Tillit status…</div>`;
  } else {
    if (state.notice) {
      const cls = state.notice.kind === "error" ? "error" : state.notice.kind === "warning" ? "warning" : "info";
      bodyHtml += `<div class="banner ${cls}"><span>${esc(state.notice.text)}</span><button type="button" class="btn-xs" data-action="dismiss-notice">✕</button></div>`;
    }
    if (s?.error) {
      bodyHtml += `<div class="banner error"><span>${esc(s.error)}</span></div>`;
    }
    if (s?.rebasing) {
      bodyHtml += `<div class="banner warning"><span>Git rebase in progress — daemon is auto-paused.</span></div>`;
    }
    if (report) {
      bodyHtml += renderSummary(triggers);
      bodyHtml += renderTable(commits, tiers, triggers);
    }
  }

  const customRepoHtml = state.showCustomRepo
    ? `<div class="custom-repo-row">
        <input id="custom-repo-input" type="text" placeholder="/path/to/git/worktree" value="${esc(state.customRepoInput || s?.repo || "")}" />
        <button type="button" class="primary" data-action="apply-custom-repo">Load</button>
        <button type="button" data-action="toggle-custom-repo">Cancel</button>
      </div>`
    : "";

  const updatedText = state.lastUpdated ? `Updated ${state.lastUpdated}` : "";

  statusMain.innerHTML = `
    <div class="header">
      <div class="title-row">
        ${logoSvg()}
        <h2 class="title">Tillit</h2>
        ${daemonBadge(report?.daemon ?? "stopped", report?.daemon_pid, report?.daemon_needs_restart)}
        ${prBadge(report?.pull_request)}
      </div>
      <div class="meta-row">${metaParts.join("")}</div>
    </div>

    <div class="toolbar">
      ${renderRepoSelect(s?.available_repos ?? [], s?.repo ?? "")}
      <button type="button" class="btn-xs" data-action="toggle-custom-repo" title="Switch to a custom worktree path">Path…</button>
      <button type="button" class="${state.autoRefresh ? "active" : ""}" data-action="toggle-auto" title="Toggle auto-refresh every 2 seconds">${state.autoRefresh ? "Auto: On" : "Auto: Off"}</button>
      <button type="button" data-action="refresh" ${state.inFlight ? "disabled" : ""}>Refresh</button>
      <div class="toolbar-spacer"></div>
      ${renderBranchActions()}
    </div>
    ${customRepoHtml}
    ${bodyHtml}
  `;

  statusFooter.innerHTML = `
    <div class="legend">
      <span><span class="sym sym-passed">✓</span> passed</span>
      <span><span class="sym sym-failed">✗</span> failed</span>
      <span><span class="sym sym-running">${RUNNING_ICON}</span> running</span>
      <span><span class="sym sym-pending">${PENDING_ICON}</span> pending</span>
      <span><span class="sym sym-skipped">${SKIPPED_ICON}</span> skipped</span>
      <span><span class="sym sym-error">!</span> error</span>
    </div>
    <span>${esc(updatedText)}</span>
  `;

  const nextTableWrap = statusMain.querySelector<HTMLElement>(".table-wrap");
  if (nextTableWrap) {
    nextTableWrap.scrollTop = tableScrollTop;
    nextTableWrap.scrollLeft = tableScrollLeft;
  }
  appEl.scrollTop = appScrollTop;
  appEl.scrollLeft = appScrollLeft;

  bindStatusEvents(statusMain);
}

function detailSignature(): string {
  return JSON.stringify({
    selectedCommit: state.selectedCommit,
    detailLoading: state.detailLoading && !state.detail,
    busyAction: state.busyAction,
    canMsg: hasCapability("message"),
    canCtx: hasCapability("updateModelContext"),
    detail: state.detail,
  });
}

function renderDetailRegion(force = false): void {
  const { appEl, detailRegion } = ensureShell();
  const sig = detailSignature();
  if (!force && sig === lastDetailSignature) {
    return;
  }
  const hadLiveLog = Boolean(detailRegion.querySelector("pre.log")) && state.detail?.validation === "running";
  const prevLogs = Array.from(detailRegion.querySelectorAll<HTMLElement>("pre.log")).map((el) => ({
    scrollTop: el.scrollTop,
    scrollLeft: el.scrollLeft,
    atBottom: el.scrollHeight - el.scrollTop - el.clientHeight < 24,
  }));
  const appScrollTop = appEl.scrollTop;

  lastDetailSignature = sig;
  detailRegion.innerHTML = renderDetail();

  const nextLogs = detailRegion.querySelectorAll<HTMLElement>("pre.log");
  nextLogs.forEach((el, idx) => {
    const prev = prevLogs[idx];
    const isRunning = state.detail?.validation === "running";
    if (isRunning && (!hadLiveLog || prev?.atBottom)) {
      el.scrollTop = el.scrollHeight;
    } else if (prev) {
      el.scrollTop = prev.scrollTop;
      el.scrollLeft = prev.scrollLeft;
    }
  });
  appEl.scrollTop = appScrollTop;

  bindActionButtons(detailRegion);
}

function render(): void {
  renderStatus();
  renderDetailRegion();
}

function bindActionButtons(scope: ParentNode): void {
  scope.querySelectorAll<HTMLButtonElement>("button[data-action]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const action = btn.dataset.action ?? "";
      handleAction(action, btn.dataset);
    });
  });
}

function bindStatusEvents(scope: ParentNode): void {
  const select = document.getElementById("repo-select") as HTMLSelectElement | null;
  if (select) {
    select.addEventListener("change", () => {
      state.selectedCommit = "";
      state.detail = null;
      state.confirmAction = "";
      renderDetailRegion();
      void fetchStatus(select.value);
    });
  }

  const input = document.getElementById("custom-repo-input") as HTMLInputElement | null;
  if (input) {
    input.addEventListener("input", () => {
      state.customRepoInput = input.value;
    });
    input.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        ev.preventDefault();
        applyCustomRepo();
      }
    });
  }

  scope.querySelectorAll<HTMLTableRowElement>("tbody tr[data-commit]").forEach((row) => {
    const pick = () => {
      const commit = row.dataset.commit ?? "";
      if (!commit) return;
      if (state.selectedCommit === commit) {
        state.selectedCommit = "";
        state.detail = null;
        render();
        return;
      }
      state.selectedCommit = commit;
      state.detail = null;
      render();
      void fetchDetail(commit);
    };
    row.addEventListener("click", pick);
    row.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter" || ev.key === " ") {
        ev.preventDefault();
        pick();
      }
    });
  });

  bindActionButtons(scope);
}

function applyCustomRepo(): void {
  const next = state.customRepoInput.trim();
  if (!next) return;
  state.showCustomRepo = false;
  state.selectedCommit = "";
  state.detail = null;
  state.confirmAction = "";
  renderDetailRegion();
  void fetchStatus(next);
}

function handleAction(action: string, data: DOMStringMap): void {
  switch (action) {
    case "refresh":
      void fetchStatus(state.status?.repo);
      if (state.selectedCommit) void fetchDetail(state.selectedCommit);
      break;
    case "toggle-auto":
      state.autoRefresh = !state.autoRefresh;
      syncPolling();
      render();
      break;
    case "toggle-hashes":
      state.showHashes = !state.showHashes;
      render();
      break;
    case "toggle-custom-repo":
      state.showCustomRepo = !state.showCustomRepo;
      if (state.showCustomRepo) state.customRepoInput = state.status?.repo ?? "";
      render();
      break;
    case "apply-custom-repo":
      applyCustomRepo();
      break;
    case "close-detail":
      state.selectedCommit = "";
      state.detail = null;
      render();
      break;
    case "dismiss-notice":
      state.notice = null;
      render();
      break;
    case "open-pr":
      if (data.url) void app.openLink({ url: data.url });
      break;
    case "retry-commit":
      if (data.commit) void runToolAction("retry_commit", { repo: state.status?.repo, commit: data.commit });
      break;
    case "retry-failed":
      void runToolAction("retry_failed", { repo: state.status?.repo });
      break;
    case "skip-commit":
      if (data.commit) void runToolAction("skip_commit", { repo: state.status?.repo, commit: data.commit });
      break;
    case "ask-merge":
      state.confirmAction = "merge";
      render();
      break;
    case "ask-squash":
      state.confirmAction = "squash";
      render();
      break;
    case "cancel-confirm":
      state.confirmAction = "";
      render();
      break;
    case "confirm-merge":
      state.confirmAction = "";
      void runToolAction("merge_pr", { repo: state.status?.repo });
      break;
    case "confirm-squash":
      state.confirmAction = "";
      void runToolAction("squash_fixups", { repo: state.status?.repo });
      break;
    case "start-daemon":
      state.confirmAction = "";
      void runToolAction("start_daemon", { repo: state.status?.repo });
      break;
    case "ask-stop-daemon":
      state.confirmAction = "stop-daemon";
      render();
      break;
    case "confirm-stop-daemon":
      state.confirmAction = "";
      void runToolAction("stop_daemon", { repo: state.status?.repo });
      break;
    case "ask-fix":
      void askAgentToFix();
      break;
    case "attach-context":
      void attachFailureContext();
      break;
  }
}

function buildFailureSummaryText(d: CommitDetailPayload): string {
  const lines = [
    `Tillit failure on commit ${shortHash(d.commit)} (${d.subject})`,
    `Full hash: ${d.commit}`,
    `Validation: ${d.validation}`,
  ];
  if (d.repo) lines.push(`Repo: ${d.repo}`);
  if (d.error) lines.push(`Error: ${d.error}`);
  if (d.note) lines.push(`Note: ${d.note}`);
  if (d.evidence?.command?.length) lines.push(`Command: ${d.evidence.command.join(" ")}`);
  const failures = d.evidence?.failures ?? [];
  for (const f of failures.slice(0, 5)) {
    const title = [f.kind, f.package, f.test].filter(Boolean).join(" ");
    if (title) lines.push(`Failure: ${title}`);
    if (f.output) lines.push(f.output.slice(0, 800));
  }
  return lines.join("\n");
}

async function askAgentToFix(): Promise<void> {
  const d = state.detail;
  if (!d) return;
  const text = `Please investigate and fix this Tillit validation failure using commit-stack fixups (do not start the Tillit daemon):\n\n${buildFailureSummaryText(d)}`;
  try {
    await app.sendMessage({ role: "user", content: [{ type: "text", text }] });
    state.notice = { kind: "info", text: `Sent ${shortHash(d.commit)} failure to conversation.` };
  } catch (err) {
    state.notice = { kind: "error", text: `Failed to send message: ${String(err)}` };
  }
  render();
}

async function attachFailureContext(): Promise<void> {
  const d = state.detail;
  if (!d) return;
  const text = buildFailureSummaryText(d);
  try {
    await app.updateModelContext({
      content: [
        {
          type: "text",
          text,
          _meta: {
            "com.google.antigravity/ui": {
              label: `Tillit: ${shortHash(d.commit)} failure`,
            },
          },
        },
      ],
    });
    state.notice = { kind: "info", text: `Attached ${shortHash(d.commit)} failure to your next message.` };
  } catch (err) {
    state.notice = { kind: "error", text: `Failed to attach context: ${String(err)}` };
  }
  render();
}

function applyStatusPayload(payload: StatusPayload): boolean {
  state.status = payload;
  state.loading = false;
  if (state.confirmAction === "stop-daemon" && payload.report?.daemon === "stopped") {
    state.confirmAction = "";
  }
  state.lastUpdated = new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  if (!state.autoRefreshInitialized) {
    state.autoRefreshInitialized = true;
    state.autoRefresh = isPanelSurface();
    syncPolling();
  }
  if (state.selectedCommit) {
    const exists = payload.report?.commits?.some((c) => c.commit === state.selectedCommit);
    if (!exists) {
      state.selectedCommit = "";
      state.detail = null;
      return true;
    }
  }
  return false;
}

async function fetchStatus(repo?: string, opts?: { silent?: boolean }): Promise<void> {
  if (state.inFlight) return;
  state.inFlight = true;
  if (!opts?.silent) {
    renderStatus();
  }
  let clearedDetail = false;
  try {
    const result = await app.callServerTool({
      name: "get_status",
      arguments: repo ? { repo } : {},
    });
    const payload = result.structuredContent as StatusPayload | undefined;
    if (payload) {
      clearedDetail = applyStatusPayload(payload);
    } else if (result.isError) {
      state.notice = { kind: "error", text: "Failed to refresh Tillit status." };
    }
  } catch (err) {
    state.notice = { kind: "error", text: `Refresh failed: ${String(err)}` };
  } finally {
    state.inFlight = false;
    renderStatus();
    if (clearedDetail) {
      renderDetailRegion();
    }
  }
}

async function fetchDetail(commit: string, opts?: { silent?: boolean }): Promise<void> {
  if (state.detailInFlight) return;
  state.detailInFlight = true;
  state.detailLoading = true;
  if (!opts?.silent) {
    renderDetailRegion();
  }
  try {
    const result = await app.callServerTool({
      name: "get_commit_detail",
      arguments: state.status?.repo ? { repo: state.status.repo, commit } : { commit },
    });
    const payload = result.structuredContent as CommitDetailPayload | undefined;
    if (payload && state.selectedCommit === commit) {
      state.detail = payload;
    }
  } catch (err) {
    state.notice = { kind: "error", text: `Failed to load commit detail: ${String(err)}` };
    renderStatus();
  } finally {
    state.detailInFlight = false;
    state.detailLoading = false;
    renderDetailRegion();
  }
}

async function runToolAction(name: string, args: Record<string, unknown>): Promise<void> {
  if (state.busyAction) return;
  state.busyAction = name;
  state.notice = null;
  render();
  try {
    const cleanArgs: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(args)) {
      if (v !== undefined && v !== "") cleanArgs[k] = v;
    }
    const result = await app.callServerTool({ name, arguments: cleanArgs });
    const payload = result.structuredContent as ActionResultPayload | undefined;
    if (payload) {
      applyStatusPayload(payload);
      if (payload.error) {
        state.notice = { kind: "error", text: payload.error };
      } else if (payload.warning) {
        state.notice = { kind: "warning", text: payload.warning };
      } else if (payload.summary) {
        state.notice = { kind: "info", text: payload.summary };
      }
      if (state.selectedCommit) {
        void fetchDetail(state.selectedCommit);
      }
    }
  } catch (err) {
    state.notice = { kind: "error", text: `Action ${name} failed: ${String(err)}` };
  } finally {
    state.busyAction = "";
    render();
  }
}

function syncPolling(): void {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer);
    pollTimer = null;
  }
  if (!state.autoRefresh) return;
  pollTimer = window.setInterval(() => {
    if (document.hidden || state.inFlight || state.busyAction) return;
    void fetchStatus(state.status?.repo, { silent: true });
    if (state.selectedCommit && state.detail?.validation === "running") {
      void fetchDetail(state.selectedCommit, { silent: true });
    }
  }, POLL_INTERVAL_MS);
}

// Register handlers BEFORE connecting so no initial notification is missed.
app.ontoolinput = () => {
  state.loading = true;
  render();
};

app.ontoolresult = (result) => {
  const payload = result.structuredContent as StatusPayload | undefined;
  if (payload) {
    applyStatusPayload(payload);
  } else {
    state.loading = false;
    state.notice = { kind: "error", text: "No structured status payload received." };
  }
  render();
};

app.ontoolcancelled = () => {
  state.loading = false;
  state.notice = { kind: "warning", text: "Status request was cancelled." };
  render();
};

app.onhostcontextchanged = (ctx) => {
  if (ctx.theme) applyDocumentTheme(ctx.theme);
  if (ctx.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
  render();
};

render();

void (async () => {
  await app.connect();
  const ctx = app.getHostContext();
  if (ctx?.theme) applyDocumentTheme(ctx.theme);
  if (ctx?.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
  render();
})();
