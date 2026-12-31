export interface RepoOption {
  path: string;
  branch?: string;
  current?: boolean;
}

export interface PullRequest {
  number: number;
  url?: string;
  state: string;
  draft?: boolean;
  mergeable?: string;
  merge_state?: string;
  review?: string;
  checks?: string;
  base?: string;
  in_sync: boolean;
  ready_to_merge?: boolean;
  unavailable?: string;
}

export interface Summary {
  validation: Record<string, number>;
  verification: Record<string, number>;
}

export interface Reproduction {
  command: string[];
  output?: string;
  validation: string;
}

export interface Failure {
  kind: string;
  package?: string;
  test?: string;
  output: string;
  output_truncated?: boolean;
  reproductions?: Reproduction[];
}

export interface Evidence {
  command: string[];
  output: string;
  output_truncated?: boolean;
  failures?: Failure[];
}

export interface TierOutcome {
  tier: number;
  validation: string;
  error?: string;
  evidence?: Evidence;
  tested_tip?: string;
}

export interface Verification {
  status: string;
  reason?: string;
  error?: string;
}

export interface StatusCommit {
  id: string;
  change: string;
  code: string;
  commits: string;
  warning?: string;
  base?: boolean;
  tested_tip?: string;
  commit: string;
  subject: string;
  fixups?: number;
  validation: string;
  error?: string;
  tiers?: TierOutcome[];
  verification: Verification;
}

export interface StatusReport {
  version: number;
  daemon: string;
  daemon_pid?: number;
  daemon_needs_restart?: boolean;
  branch: string;
  tip: string;
  boundary: string;
  pull_request?: PullRequest;
  summary: Summary;
  commits: StatusCommit[];
}

export interface StatusPayload {
  surface?: "card" | "panel";
  repo: string;
  available_repos?: RepoOption[];
  triggers?: string[];
  tiers?: number[];
  can_squash?: boolean;
  has_failed?: boolean;
  fixup_count?: number;
  rebasing?: boolean;
  report?: StatusReport;
  error?: string;
  message?: string;
  updated_at?: string;
}

export interface ActionResultPayload extends StatusPayload {
  action?: string;
  summary?: string;
  warning?: string;
}

export interface LiveLogPayload {
  output: string;
  truncated?: boolean;
  active?: boolean;
}

export interface CommitDetailPayload {
  repo: string;
  commit: string;
  id: string;
  subject: string;
  base?: boolean;
  validation: string;
  tested_tip?: string;
  error?: string;
  note?: string;
  tiers?: TierOutcome[];
  evidence?: Evidence;
  live_log?: LiveLogPayload;
  verification: Verification;
  action_error?: string;
}
