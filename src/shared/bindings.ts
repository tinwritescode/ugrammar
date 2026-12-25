// Generated from the Go types in internal/ipc by its TestTypeScriptBindings. Do not edit.

export type AppInfo = {
  id: string;
  name?: string;
  icon?: string;
};

export type Choice = "accept" | "dismiss" | "later";

export type ConnectionStatus = {
  ok: boolean;
  message: string;
};

export type DiffKind = "equal" | "delete" | "insert";

export type DiffOp = {
  type: DiffKind;
  text: string;
};

export type Hotkey = {
  key: string;
  mods: Array<Mod>;
};

export type Insight = {
  from: string;
  to: string;
  count: number;
  note?: string;
};

export type Lang = "en" | "vi";

export type Mod = "cmd" | "alt" | "ctrl" | "shift";

export type PendingFix = {
  id: number;
  appName?: string;
  ops: Array<DiffOp>;
  notes: Array<string>;
};

export type PermissionId = "accessibility";

export type PermissionStatus = {
  id: PermissionId;
  granted: boolean;
  asked: boolean;
  stale: boolean;
};

export type PopoverKind = "diff" | "message" | "loading" | "note";

export type PopoverPayload = {
  kind: PopoverKind;
  original?: string;
  corrected?: string;
  ops?: Array<DiffOp>;
  message?: string;
  appName?: string;
  notes?: Array<string>;
  esc: boolean;
  lang: Lang;
};

export type Provider = "openai" | "claudeCli";

export type Settings = {
  endpoint: string;
  model: string;
  timeoutMs: number;
  dictionary: Array<string>;
  excludedApps: Array<string>;
  hotkey: Hotkey;
  paused: boolean;
  explain: boolean;
  autoCheck: boolean;
  quickFix: boolean;
  style: Tone | null;
  appStyles: { [key in string]: Tone | null };
  explainLang: string;
  firstRunAcknowledged: boolean;
  provider: Provider;
  claudeModel: string;
  claudePath: string;
  language: Lang | null;
  accessibilityEverGranted: boolean;
};

export type StatusKind = "idle" | "checking" | "paused" | "error" | "needs_permission";

export type Tone = "natural" | "formal" | "friendly" | "short" | "translate";

export type TrayState = {
  status: StatusKind;
  message?: string;
  settings: Settings;
  hotkey: string;
  insights: Array<Insight>;
  week: WeekSummary;
  hasApiKey: boolean;
  update?: string;
  updateNote?: UpdateNote;
  pending: Array<PendingFix>;
  permissions: Array<PermissionStatus>;
  launchAtLogin: boolean;
};

export type UpdateNote = "checking" | "downloading" | "up_to_date" | "failed" | "unsupported";

export type Week = {
  words: number;
  fixes: number;
};

export type WeekSummary = {
  this: Week;
  last: Week;
};
