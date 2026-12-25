import { Call, Events } from "@wailsio/runtime";
import type { ProofyApi } from "../shared/ipc";

// Methods of the Go side's app.API. Their argument and result types are generated into src/shared/bindings.ts.
const call = (method: string, ...args: unknown[]) => Call.ByName(`github.com/tinwritescode/ugrammar/internal/app.API.${method}`, ...args);

export const proofy: ProofyApi = {
  onPopover: (cb) => {
    Events.On("popover:show", (e) => cb(e.data));
    // The first show can land before this listener is registered.
    void call("PopoverCurrent").then((p) => p && cb(p));
  },
  popoverAction: (action) => void call("PopoverAction", action),
  pendingAction: (id, action) => void call("PendingAction", id, action),
  addWord: (word) => void call("AddWord", word),
  popoverSkip: (fixes) => void call("PopoverSkip", fixes),
  popoverResize: (height, width) => void call("PopoverResize", height, width ?? 0),
  checkUpdate: () => void call("CheckUpdate"),
  clearInsights: () => call("ClearInsights"),
  saveSettings: (patch) => call("SaveSettings", patch),
  setLaunchAtLogin: (enabled) => call("SetLaunchAtLogin", enabled),
  setApiKey: (key) => call("SetAPIKey", key),
  testConnection: (draft) => call("TestConnection", draft),
  pickApp: () => call("PickApp").then((id) => id || null),
  appInfo: (ids) => call("AppInfo", ids),
  getTray: () => call("GetTray"),
  onTray: (cb) => void Events.On("tray:state", (e) => cb(e.data)),
  trayAction: (action) => void call("TrayAction", action),
  trayResize: (height) => void call("TrayResize", height),
  appVersion: () => call("AppVersion"),
  checkPermissions: () => call("CheckPermissions"),
  pinTray: (pinned) => void call("PinTray", pinned),
  dragApp: () => void call("DragApp"),
  onOpenPermissions: (cb) => void Events.On("tray:open_permissions", () => cb()),
};
