// Types the Go side sends or reads are generated from it into ./bindings.ts (internal/ipc's
// TestTypeScriptBindings rewrites them); only UI-side types are written here.
import type { AppInfo, ConnectionStatus, PermissionStatus, PopoverPayload, Settings, Tone, TrayState } from "./bindings";

export type { DiffOp, Hotkey, Insight, Lang, PendingFix, PermissionId, Provider, StatusKind, UpdateNote } from "./bindings";
export type { AppInfo, PermissionStatus, PopoverPayload, Settings, Tone, TrayState };
export type TestResult = ConnectionStatus;

/** Engine settings typed in the setup view, tested before they are saved. */
export type EngineDraft = Pick<Settings, "provider" | "endpoint" | "model" | "claudeModel" | "claudePath">;

export type TrayAction = "quit" | "ax" | "reset_ax" | "reveal_app" | "github" | "license" | "restart" | Tone;

export interface ProofyApi {
  onPopover(cb: (p: PopoverPayload) => void): void;
  popoverAction(action: "accept" | "dismiss"): void;
  pendingAction(id: number, action: "accept" | "dismiss"): void;
  /** Adds a word to the dictionary, which the engine never changes. */
  addWord(word: string): void;
  /** The diff's fixes the user turned off; Accept (button or ⌘↩) writes only the rest. */
  popoverSkip(fixes: number[]): void;
  popoverResize(height: number, width?: number): void;
  checkUpdate(): void;
  clearInsights(): Promise<void>;
  saveSettings(patch: Partial<Settings>): Promise<void>;
  setLaunchAtLogin(enabled: boolean): Promise<void>;
  setApiKey(key: string): Promise<void>;
  testConnection(draft: { settings: EngineDraft; apiKey?: string }): Promise<TestResult>;
  pickApp(): Promise<string | null>;
  appInfo(ids: string[]): Promise<AppInfo[]>;
  getTray(): Promise<TrayState>;
  onTray(cb: (s: TrayState) => void): void;
  trayAction(a: TrayAction): void;
  trayResize(height: number): void;
  appVersion(): Promise<string>;
  /** Re-probes every permission; the permissions screen polls this while it's open. */
  checkPermissions(): Promise<PermissionStatus[]>;
  /** Keeps the panel up when it loses focus, while the user grants a permission in System Settings. */
  pinTray(pinned: boolean): void;
  /** Starts a native drag of the app itself, to drop on the Accessibility list. */
  dragApp(): void;
  /** Fired when launch itself opens the panel on the permissions screen (missing/stale Accessibility). */
  onOpenPermissions(cb: () => void): void;
}
