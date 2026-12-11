// ============================================================================
// envk desktop bridge — the Tauri replacement for the Electron preload
// (`public/app/client/electron/src/preload.ts`). Imported first from
// index.tsx so `window.electron` exists before React mounts and before any
// app code runs. Contract: `ElectronWindow["electron"]`
// (`core/src/types/electron.ts`); commands: `src-tauri/src/bridge.rs` (3.1)
// and `ua_auth::core_proc_http` (2.4).
//
// Binding rules from the migration brief (task 3.2):
// - `ui_logger` / `report_error_dialog` block in Rust while a dialog is open:
//   fire-and-forget, never awaited (the preload used `ipcRenderer.send`).
// - The Stripe-form methods are no-ops: the Tauri shell has no Stripe window
//   and the billing entry points are hidden (`desktopSupportsBilling`).
// - `download_and_install_upgrades` / `restart_with_latest_version` are the
//   6.2 updater commands (confirm dialog + progress/complete/error events);
//   still fire-and-forget so a failed invoke cannot crash the upgrade-status
//   component (the upgrade-error event carries the failure to the UI).
// - The 2.4 `bridge_stub.js` init-script is replaced by this module, fetch
//   bridge included (the frozen core process sends no CORS headers, so its
//   requests route through `core_proc_http`, loopback-guarded, UA injected
//   in Rust).
// ============================================================================

import { invoke } from "@tauri-apps/api/core";
import { listen as tauriListen } from "@tauri-apps/api/event";
import {
  AvailableClientUpgrade,
  ClientUpgradeProgress,
  ElectronWindow,
} from "@core/types/electron";

// Billing needs the Electron Stripe window, which the Tauri shell does not
// provide; the sidebar billing entry points gate on this flag.
export const desktopSupportsBilling = false;

const isTauri = !!(window as any).__TAURI_INTERNALS__?.invoke;

// In a plain browser there is no Rust core: the bridge degrades to no-ops.
// Without these guards ui_logger's batched console.log -> invoke failure ->
// catch console.log feeds its own batch in an endless loop.
const listen = (isTauri
  ? tauriListen
  : () => Promise.resolve(() => {})) as typeof tauriListen;

// Fire-and-forget invoke (the preload's `ipcRenderer.send` equivalents). The
// catch keeps a failed command from surfacing as an unhandled rejection,
// which would trip ui_logger's window.onerror -> report-error-dialog loop.
const fire = (cmd: string, args?: Record<string, unknown>) => {
  if (!isTauri) return;
  invoke(cmd, args).catch((e) => console.log(`[desktop_bridge] ${cmd} failed`, e));
};

// Dialog invokes: a bridge error resolves undefined, the Electron dialog's
// "cancelled" shape (callers all branch on the path being set).
const invokeOrCancel = <T>(cmd: string, args?: Record<string, unknown>) =>
  isTauri
    ? invoke<T>(cmd, args).catch((e) => {
        console.log(`[desktop_bridge] ${cmd} failed`, e);
        return undefined;
      })
    : Promise.resolve(undefined);

const listenFailed = (e: any) =>
  console.log("[desktop_bridge] event listener registration failed", e);

// registerUpgradeProgressHandler replaces the previous listener (the preload
// `ipcRenderer.off`d the old one); listen() is async, so a sequence number
// makes the latest registration win even mid-registration.
let progressSeq = 0;

// Stripe no-op state: openStripeForm reports the (nonexistent) form as
// immediately closed, and a close handler registered after the "open" fires
// at once — updatePaymentSource then resolves undefined, which every caller
// already treats as "user cancelled".
let stripeFormOpen = false;
const closeStripeHandlers = new Set<() => void>();

const electron: ElectronWindow["electron"] = {
  chooseFilePath: (title, defaultPath) =>
    invokeOrCancel<string>("choose_file_path", { title, defaultPath }),

  chooseFile: (message, filters) =>
    invokeOrCancel<string>("choose_file", { message, filters }),

  chooseDir: (message) => invokeOrCancel<string>("choose_dir", { message }),

  quit: () => fire("quit"),

  registerUpgradeAvailableHandler: (handler) => {
    listen<AvailableClientUpgrade>("upgrade-available", (e) => {
      console.log("on upgrade-available", e.payload);
      handler(e.payload);
    }).catch(listenFailed);
  },

  registerUpgradeProgressHandler: (handler) => {
    const seq = ++progressSeq;
    listen<ClientUpgradeProgress>("upgrade-progress", (e) => {
      if (seq == progressSeq) {
        console.log("on upgrade-progress", e.payload);
        handler(e.payload);
      }
    })
      .then((unlisten) => {
        if (seq != progressSeq) unlisten();
      })
      .catch(listenFailed);
  },

  registerUpgradeCompleteHandler: (handler) => {
    listen("upgrade-complete", () => {
      console.log("on upgrade-complete");
      handler();
    }).catch(listenFailed);
  },

  registerUpgradeErrorHandler: (handler) => {
    listen("upgrade-error", () => {
      console.log("on upgrade-error");
      handler();
    }).catch(listenFailed);
  },

  // 6.2 updater commands: download/install (rfd confirm, then upgrade-progress/
  // complete/error events) and restart into the installed version.
  downloadAndInstallUpgrades: () => fire("download_and_install_upgrades"),

  restartWithLatestVersion: () => fire("restart_with_latest_version"),

  openStripeForm: (_params) => {
    stripeFormOpen = true;
    closeStripeHandlers.forEach((handler) => handler());
  },

  closeStripeForm: () => {},

  registerCloseStripeFormHandler: (handler) => {
    closeStripeHandlers.add(handler);
    if (stripeFormOpen) handler();
  },

  deregisterCloseStripeFormHandler: (handler) => {
    closeStripeHandlers.delete(handler);
  },

  // Fire-and-forget (binding): blocks in Rust while an uncaught-error dialog
  // is open.
  uiLogger: (batch) => fire("ui_logger", { batch }),

  reportError: (msg, userId, email) =>
    fire("report_error", { msg, userId, email }),

  // Fire-and-forget (binding): blocks in Rust while the dialog is open.
  reportErrorDialog: (msg) => fire("report_error_dialog", { msg }),

  registerLostCoreHandler: (handler) => {
    listen("lost-core-process", () => {
      console.log("on lost-core-process");
      handler();
    }).catch(listenFailed);
  },

  registerStartedCoreHandler: (handler) => {
    listen("core-process-alive", () => {
      console.log("on core-process-alive");
      handler();
    }).catch(listenFailed);
  },
};

(window as unknown as ElectronWindow).electron = electron;

// --- core-process fetch bridge (moved from the 2.4 bridge_stub.js) ----------
const CORE_PROC_RE = /^https?:\/\/(localhost|127\.0\.0\.1):1904[79]\//;

if (isTauri) {
  const nativeFetch = window.fetch.bind(window);
  window.fetch = async (input: RequestInfo, init?: RequestInit) => {
    const url =
      typeof input === "string" ? input : input && input.url ? input.url : String(input);
    if (!CORE_PROC_RE.test(url)) return nativeFetch(input, init);

    const req = typeof input === "string" ? undefined : input;
    init = init || {};
    const headers: Record<string, string> = {};
    const rawHeaders = init.headers || req?.headers;
    if (rawHeaders) {
      new Headers(rawHeaders).forEach((value, name) => (headers[name] = value));
    }
    const res = await invoke<{ status: number; body: string }>("core_proc_http", {
      method: init.method || req?.method || "GET",
      url,
      headers,
      body: init.body != null ? String(init.body) : null,
      timeoutMs:
        typeof (init as { timeout?: number }).timeout === "number"
          ? (init as { timeout?: number }).timeout
          : null,
    });
    return new Response(res.body, {
      status: res.status,
      headers: { "content-type": "application/json" },
    });
  };

  // WebKitGTK shows its default browser context menu (Back/Reload/Inspect
  // Element) on right-click; the Electron shell shows none. A canceled DOM
  // contextmenu event makes WebKitGTK skip its native menu; keyboard
  // copy/paste/select-all are unaffected (8.2 visual pass).
  window.addEventListener("contextmenu", (e) => e.preventDefault());
}
