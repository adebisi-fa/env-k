// ============================================================================
// envk Tauri bridge STUB — task 2.4 (spike). One file on purpose: task 3.2
// replaces this wholesale with the real `window.electron` bridge over
// @tauri-apps/api (design.md Decision 2). Everything here is a stopgap so the
// frozen UI boots in the Tauri webview:
//
// 1. `window.electron` no-op stub — the React app crashes on mount without
//    the preload bridge (2.3 finding: registerUpgradeProgressHandler
//    TypeError). Every method resolves undefined (await-safe "cancelled").
//
// 2. Core-process fetch bridge — the frozen core process sends no CORS
//    headers and upstream relied on Electron's file:// origin (2.3 finding).
//    From the Tauri origin the UI's http://localhost:19047 fetches are
//    CORS-blocked, so window.fetch is overridden to route those requests
//    through the Rust `core_proc_http` command (loopback-guarded, UA
//    injected there). design.md Decision 5 fallback, kept out of the UI
//    source so the UI stays untouched.
// ============================================================================
(() => {
  if (window.__envkBridgeStub) return;
  window.__envkBridgeStub = true;

  // --- window.electron stub -------------------------------------------------
  if (!window.electron) {
    window.electron = new Proxy(
      {},
      {
        get: (_target, prop) => (...args) => {
          console.log("[envk stub] window.electron." + String(prop), args);
          return undefined;
        },
      }
    );
  }

  // --- core-process fetch bridge ---------------------------------------------
  const invoke = window.__TAURI_INTERNALS__ && window.__TAURI_INTERNALS__.invoke;
  if (!invoke) return; // not in a Tauri webview (plain browser dev) — leave fetch alone

  const CORE_PROC_RE = /^https?:\/\/(localhost|127\.0\.0\.1):1904[79]\//;
  const nativeFetch = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const url =
      typeof input === "string" ? input : input && input.url ? input.url : String(input);
    if (!CORE_PROC_RE.test(url)) return nativeFetch(input, init);

    const req = typeof input === "string" ? {} : input;
    init = init || {};
    const headers = {};
    const rawHeaders = init.headers || (req.headers);
    if (rawHeaders) {
      for (const [name, value] of new Headers(rawHeaders)) headers[name] = value;
    }
    const res = await invoke("core_proc_http", {
      method: init.method || req.method || "GET",
      url,
      headers,
      body: init.body != null ? String(init.body) : null,
      timeoutMs: typeof init.timeout === "number" ? init.timeout : null,
    });
    return new Response(res.body, {
      status: res.status,
      headers: { "content-type": "application/json" },
    });
  };
})();
