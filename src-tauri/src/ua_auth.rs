//! UA-auth plumbing: derive the core-process auth token the way the CLI does
//! and get it onto the window's User-Agent before the UI loads.
//!
//! Ported from `public/app/core/src/lib/client_store/key_store.ts`
//! (`getCoreProcAuthToken`) — the core process (`server.ts`
//! `authenticateUserAgent`) decrypts the third `|`-separated UA field with the
//! root device key's `auth` field, so both sides must match byte-for-byte:
//!
//! - device key storage mirrors `key_store.ts`: OS credential store
//!   (`SERVICE_NAME`/`DEVICE_KEY` copied verbatim) on macOS/Windows only;
//!   everywhere else the `conf` file fallback
//!   (`<config dir>/envkey/envkey-keystore-fallback.json`, AES-256-CBC,
//!   `iv || ':' || ciphertext`, PBKDF2-HMAC-SHA512(password=encryptionKey,
//!   salt=utf8(iv), 10000, 32) — conf 7.1.2's format).
//! - token = base64(JSON {nonce,data}) where {nonce,data} is
//!   tweetnacl `secretbox` (XSalsa20-Poly1305) of `CORE_PROC_AUTH_TOKEN`
//!   under key = sha256(deviceKey.auth).
//!
//! Tauri/wry expose no runtime User-Agent setter, so each platform goes
//! through its raw webview handle and reloads the window, guaranteeing the UA
//! is in effect for the document load, all subrequests, and the websocket
//! handshake:
//! - Linux/FreeBSD: webkit2gtk `WebKitSettings::set_user_agent`
//!   (`PlatformWebview::inner`) + `load_uri`.
//! - Windows: WebView2 `ICoreWebView2Settings3::SetUserAgent`
//!   (`PlatformWebview::controller`) + `ICoreWebView2::Navigate`.
//! - macOS: WKWebView `customUserAgent` (`PlatformWebview::inner`) + `reload`.

use std::sync::Mutex;
use std::time::{Duration, Instant};

use base64::Engine;
use serde::Serialize;
use sha2::Digest;
use tauri::{AppHandle, Manager, State};

/// `CORE_PROC_AGENT_NAME` in `core/src/types/client/index.ts`.
pub const CORE_PROC_AGENT_NAME: &str = "EnvKey-Client";
/// `CORE_PROC_AUTH_TOKEN` in the same file.
const CORE_PROC_AUTH_TOKEN: &str = "envkey-core-process-auth-34e710d499b12d3a0bdb7bf5b3b038ea";

/// `SERVICE_NAME` / `DEVICE_KEY` in `key_store.ts` — copied verbatim.
#[cfg(any(target_os = "macos", target_os = "windows"))]
const KEYRING_SERVICE: &str = "com.envkey.local-server.root-device-key";
const KEYRING_ENTRY: &str = "root-device-key";

/// `fallbackStore()` encryptionKey in `key_store.ts` — copied verbatim.
#[cfg(not(any(target_os = "macos", target_os = "windows")))]
const CONF_ENCRYPTION_KEY: &str = "7d359d90209b490b9771c3658543a06d";

/// The CLI creates the device key during `core start`, so re-read for a
/// while after the core process comes up before giving up.
const TOKEN_TIMEOUT: Duration = Duration::from_secs(10);
const TOKEN_POLL: Duration = Duration::from_millis(200);

/// Shared state: the proxied-HTTP client and the auth token (set once the
/// UA is attached; the fetch bridge in the UI's `lib/desktop_bridge.ts`
/// needs it too).
pub struct AppState {
    pub http: reqwest::Client,
    pub token: Mutex<Option<String>>,
}

impl Default for AppState {
    fn default() -> Self {
        Self {
            http: reqwest::Client::new(),
            token: Mutex::new(None),
        }
    }
}

/// Wait for the device key (the CLI creates it during `core start`), then set
/// the window User-Agent to `EnvKey-Client|envk|<token>` and reload so the UI
/// loads with the UA in place (preloader gate + websocket handshake).
pub fn attach_user_agent(app: &AppHandle) -> Result<(), String> {
    let start = Instant::now();
    let token = loop {
        match core_proc_auth_token() {
            Ok(token) => break token,
            Err(err) if start.elapsed() > TOKEN_TIMEOUT => return Err(err),
            Err(_) => std::thread::sleep(TOKEN_POLL),
        }
    };

    let window = app
        .get_webview_window("main")
        .ok_or("main window not found")?;
    *app.state::<AppState>().token.lock().unwrap() = Some(token.clone());

    let ua = format!("{CORE_PROC_AGENT_NAME}|envk|{token}");
    let reload_target = window.url().map_err(|e| e.to_string())?.clone();
    window
        .with_webview(move |webview| {
            set_webview_user_agent(&webview, &ua);
            // Reload so the document itself (not just later requests) loads
            // with the UA — "UA set before navigation", atomically on the
            // webview's own thread.
            reload_webview(&webview, reload_target.as_str());
        })
        .map_err(|e| e.to_string())?;
    println!("[envk] user agent set (token {} bytes), reloading UI", token.len());
    Ok(())
}

#[cfg(any(target_os = "linux", target_os = "freebsd"))]
fn set_webview_user_agent(webview: &tauri::webview::PlatformWebview, ua: &str) {
    // Same mechanism wry uses for its creation-time UA attribute, applied at
    // runtime (webkitgtk 6.0 moved the UA onto WebKitSettings).
    use webkit2gtk::{SettingsExt, WebViewExt};
    if let Some(settings) = webview.inner().settings() {
        settings.set_user_agent(Some(ua));
    }
}

#[cfg(any(target_os = "linux", target_os = "freebsd"))]
fn reload_webview(webview: &tauri::webview::PlatformWebview, url: &str) {
    webkit2gtk::WebViewExt::load_uri(&webview.inner(), url);
}

// macOS/Windows: wry only exposes the UA at webview creation, so set it on
// the live webview through the platform handle, then reload (same
// set-then-reload discipline as Linux). Compile-verified for both targets;
// runtime behaviour (WKWebView UA timing, WebView2 Settings3 availability on
// the installed runtime) awaits a real host — see the parity checklist.
#[cfg(target_os = "windows")]
fn set_webview_user_agent(webview: &tauri::webview::PlatformWebview, ua: &str) {
    use webview2_com::Microsoft::Web::WebView2::Win32::ICoreWebView2Settings3;
    use windows_core::{Interface, PCWSTR};
    // SetUserAgent lives on ICoreWebView2Settings3 (WebView2 runtime >= 92,
    // Evergreen has shipped it since 2021); cast fails closed on older ones.
    let wide = wide_string(ua);
    // SAFETY: plain COM property getters on the live controller, called on
    // the main thread inside with_webview (the thread that owns the webview).
    let settings = unsafe {
        webview
            .controller()
            .CoreWebView2()
            .and_then(|core| core.Settings())
    };
    let settings = match settings {
        Ok(settings) => settings,
        Err(_) => return,
    };
    if let Ok(settings3) = settings.cast::<ICoreWebView2Settings3>() {
        unsafe {
            let _ = settings3.SetUserAgent(PCWSTR::from_raw(wide.as_ptr()));
        }
    }
}

#[cfg(target_os = "windows")]
fn reload_webview(webview: &tauri::webview::PlatformWebview, url: &str) {
    use windows_core::PCWSTR;
    let wide = wide_string(url);
    // SAFETY: as in set_webview_user_agent — main-thread COM call.
    if let Ok(core) = unsafe { webview.controller().CoreWebView2() } {
        unsafe {
            let _ = core.Navigate(PCWSTR::from_raw(wide.as_ptr()));
        }
    }
}

#[cfg(target_os = "windows")]
fn wide_string(s: &str) -> Vec<u16> {
    s.encode_utf16().chain(std::iter::once(0)).collect()
}

#[cfg(target_os = "macos")]
fn set_webview_user_agent(webview: &tauri::webview::PlatformWebview, ua: &str) {
    use objc2_foundation::NSString;
    use objc2_web_kit::WKWebView;
    // SAFETY: `inner()` is the live WKWebView pointer for this window's
    // webview, valid for the duration of the with_webview closure (main
    // thread). customUserAgent applies to every request started after it.
    let webview: &WKWebView = unsafe { &*(webview.inner().cast::<WKWebView>()) };
    let ua = NSString::from_str(ua);
    unsafe { webview.setCustomUserAgent(Some(&ua)) };
}

#[cfg(target_os = "macos")]
fn reload_webview(webview: &tauri::webview::PlatformWebview, _url: &str) {
    use objc2_web_kit::WKWebView;
    // SAFETY: as above; reload() re-navigates the current document.
    let webview: &WKWebView = unsafe { &*(webview.inner().cast::<WKWebView>()) };
    unsafe {
        webview.reload();
    }
}

// Other unixes (dragonfly/netbsd/openbsd): no handle path implemented; the
// fork ships three OSes.
#[cfg(not(any(
    target_os = "linux",
    target_os = "freebsd",
    target_os = "macos",
    target_os = "windows"
)))]
fn set_webview_user_agent(_webview: &tauri::webview::PlatformWebview, _ua: &str) {}

#[cfg(not(any(
    target_os = "linux",
    target_os = "freebsd",
    target_os = "macos",
    target_os = "windows"
)))]
fn reload_webview(_webview: &tauri::webview::PlatformWebview, _url: &str) {}

/// `key_store.getCoreProcAuthToken`: device key `auth` -> encrypted token.
pub fn core_proc_auth_token() -> Result<String, String> {
    let auth = device_key_auth()?;
    token_for_auth(&auth)
}

fn token_for_auth(auth: &str) -> Result<String, String> {
    use xsalsa20poly1305::aead::{Aead, KeyInit, OsRng};
    use xsalsa20poly1305::XSalsa20Poly1305;

    let digest = sha2::Sha256::digest(auth.as_bytes());
    let key: [u8; 32] = digest.as_slice().try_into().map_err(|e: std::array::TryFromSliceError| e.to_string())?;
    let cipher = XSalsa20Poly1305::new_from_slice(&key).map_err(|e| e.to_string())?;
    let nonce = XSalsa20Poly1305::generate_nonce(&mut OsRng);
    let data = cipher
        .encrypt(&nonce, CORE_PROC_AUTH_TOKEN.as_bytes())
        .map_err(|e| format!("secretbox: {e}"))?;

    let b64 = |bytes: &[u8]| base64::engine::general_purpose::STANDARD.encode(bytes);
    let mut json = serde_json::json!({ "nonce": b64(&nonce), "data": b64(&data) }).to_string();
    // WebKitGTK rejects '=' in UA values, and the core process decodes the
    // token with tweetnacl-util, whose base64 validator demands padding for
    // lengths ≡ 2 mod 3. Pad the plaintext JSON with spaces (JSON.parse
    // ignores them) to a multiple of 3 so the base64 never needs padding.
    while json.len() % 3 != 0 {
        json.push(' ');
    }
    Ok(b64(json.as_bytes()))
}

#[cfg(test)]
fn decrypt_token_for_auth(auth: &str, token: &str) -> Result<String, String> {
    use xsalsa20poly1305::aead::{generic_array::GenericArray, Aead, KeyInit};
    use xsalsa20poly1305::XSalsa20Poly1305;

    let decoded = base64::engine::general_purpose::STANDARD
        .decode(token)
        .map_err(|e| format!("token base64: {e}"))?;
    let envelope: serde_json::Value =
        serde_json::from_slice(&decoded).map_err(|e| format!("token json: {e}"))?;
    let field = |name: &str| {
        base64::engine::general_purpose::STANDARD
            .decode(envelope.get(name)?.as_str()?)
            .ok()
    };
    let (nonce, data) = match (field("nonce"), field("data")) {
        (Some(n), Some(d)) => (n, d),
        _ => return Err("token missing nonce/data".into()),
    };
    if nonce.len() != 24 {
        return Err("token nonce must be 24 bytes".into());
    }
    let digest = sha2::Sha256::digest(auth.as_bytes());
    let key: [u8; 32] = digest
        .as_slice()
        .try_into()
        .map_err(|e: std::array::TryFromSliceError| e.to_string())?;
    let plain = XSalsa20Poly1305::new_from_slice(&key)
        .map_err(|e| e.to_string())?
        .decrypt(GenericArray::from_slice(&nonce), data.as_slice())
        .map_err(|_| "token decryption failed".to_string())?;
    String::from_utf8(plain).map_err(|e| e.to_string())
}

#[cfg(any(target_os = "macos", target_os = "windows"))]
fn device_key_auth() -> Result<String, String> {
    let password = keyring::Entry::new(KEYRING_SERVICE, KEYRING_ENTRY)
        .map_err(|e| e.to_string())?
        .get_password()
        .map_err(|e| format!("reading {KEYRING_SERVICE}/{KEYRING_ENTRY}: {e}"))?;
    auth_from_json_str(&password)
}

#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn device_key_auth() -> Result<String, String> {
    let path = fallback_store_path()?;
    let bytes = std::fs::read(&path).map_err(|e| format!("reading {}: {e}", path.display()))?;
    let store = conf_decrypt(&bytes)?;
    store
        .get(KEYRING_ENTRY)
        .and_then(|v| v.get("auth"))
        .and_then(|v| v.as_str())
        .map(str::to_string)
        .ok_or_else(|| format!("no root-device-key in {}", path.display()))
}

/// conf 7.1.2 `store` getter: `iv(16) || ':' || AES-256-CBC ciphertext`,
/// password = PBKDF2-HMAC-SHA512(encryptionKey, utf8(iv), 10000, 32).
#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn conf_decrypt(bytes: &[u8]) -> Result<serde_json::Value, String> {
    use cbc::cipher::{block_padding::Pkcs7, BlockModeDecrypt, KeyIvInit};

    if bytes.len() < 18 || bytes[16] != b':' {
        return Err("keystore fallback: unexpected format (no IV marker)".into());
    }
    let (iv, ciphertext) = (&bytes[..16], &bytes[17..]);
    // Node's `iv.toString()` is a lossy UTF-8 decode; match it exactly.
    let salt = String::from_utf8_lossy(iv);
    let mut password = [0u8; 32];
    pbkdf2::pbkdf2_hmac::<sha2::Sha512>(
        CONF_ENCRYPTION_KEY.as_bytes(),
        salt.as_bytes(),
        10_000,
        &mut password,
    );
    let plain = <cbc::Decryptor<aes::Aes256> as KeyIvInit>::new_from_slices(&password, iv)
        .map_err(|e| format!("keystore fallback cipher init: {e}"))?
        .decrypt_padded_vec::<Pkcs7>(ciphertext)
        .map_err(|e| format!("keystore fallback decrypt: {e}"))?;
    serde_json::from_slice(&plain).map_err(|e| format!("keystore fallback json: {e}"))
}

#[cfg(not(any(target_os = "macos", target_os = "windows")))]
fn fallback_store_path() -> Result<std::path::PathBuf, String> {
    let config_dir = std::env::var_os("XDG_CONFIG_HOME")
        .map(std::path::PathBuf::from)
        .or_else(|| {
            std::env::var_os("HOME")
                .map(|home| std::path::PathBuf::from(home).join(".config"))
        })
        .ok_or("no config directory (set XDG_CONFIG_HOME or HOME)")?;
    // conf's env-paths: projectName "envkey", projectSuffix "".
    Ok(config_dir.join("envkey").join("envkey-keystore-fallback.json"))
}

#[cfg(any(test, any(target_os = "macos", target_os = "windows")))]
fn auth_from_json_str(json: &str) -> Result<String, String> {
    let value: serde_json::Value = serde_json::from_str(json).map_err(|e| e.to_string())?;
    value
        .get("auth")
        .and_then(|v| v.as_str())
        .map(str::to_string)
        .ok_or_else(|| "device key has no auth field".into())
}

/// Response shape handed back to the UI's fetch bridge
/// (`ui/src/lib/desktop_bridge.ts`).
#[derive(Serialize)]
pub struct ProcResponse {
    pub status: u16,
    pub body: String,
}

/// Same-origin stand-in: the frozen core process sends no CORS headers, so the
/// UI's bridge shim routes its requests through here (Rust -> core process,
/// UA injected). Guarded to the core process's own loopback ports.
#[tauri::command]
pub async fn core_proc_http(
    state: State<'_, AppState>,
    method: String,
    url: String,
    headers: Option<std::collections::HashMap<String, String>>,
    body: Option<String>,
    timeout_ms: Option<u64>,
) -> Result<ProcResponse, String> {
    let parsed = tauri::Url::parse(&url).map_err(|e| e.to_string())?;
    let allowed = parsed.scheme() == "http"
        && matches!(parsed.host_str(), Some("localhost") | Some("127.0.0.1"))
        && matches!(
            parsed.port(),
            Some(crate::core_proc::CORE_PROC_MAIN_PORT)
                | Some(crate::core_proc::CORE_PROC_STATUS_PORT)
        );
    if !allowed {
        return Err(format!("core_proc_http: refusing {url}"));
    }
    let method = reqwest::Method::from_bytes(method.as_bytes()).map_err(|e| e.to_string())?;
    if method != reqwest::Method::GET && method != reqwest::Method::POST {
        return Err(format!("core_proc_http: method {method} not allowed"));
    }

    let token = state
        .token
        .lock()
        .unwrap()
        .clone()
        .ok_or("core_proc_http: auth token not ready")?;

    let mut request = state
        .http
        .request(method, parsed)
        .header(
            "User-Agent",
            format!("{CORE_PROC_AGENT_NAME}|envk|{token}"),
        )
        .timeout(Duration::from_millis(timeout_ms.unwrap_or(10_000)));
    if let Some(headers) = headers {
        for (name, value) in headers {
            if !matches!(
                name.to_lowercase().as_str(),
                "host" | "content-length" | "user-agent"
            ) {
                request = request.header(name, value);
            }
        }
    }
    if let Some(body) = body {
        request = request.body(body);
    }

    let response = request.send().await.map_err(|e| e.to_string())?;
    let status = response.status().as_u16();
    let body = response.text().await.map_err(|e| e.to_string())?;
    Ok(ProcResponse { status, body })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn fixture(name: &str) -> std::path::PathBuf {
        [env!("CARGO_MANIFEST_DIR"), "tests", "fixtures", name]
            .iter()
            .collect()
    }

    #[cfg(not(any(target_os = "macos", target_os = "windows")))]
    #[test]
    fn conf_fixture_decrypts_to_device_key() {
        let store = conf_decrypt(&std::fs::read(fixture("keystore-fallback.json")).unwrap())
            .expect("fixture decrypts");
        assert_eq!(
            store["root-device-key"]["auth"]
                .as_str()
                .unwrap(),
            "fixtureauth0123456789ab"
        );
    }

    #[test]
    fn rust_token_decrypts_back_to_core_proc_auth_token() {
        let auth = "fixtureauth0123456789ab";
        let token = token_for_auth(auth).unwrap();
        assert!(
            !token.contains('='),
            "UA token must be padding-free (WebKit rejects '=' in UA values)"
        );
        assert_eq!(
            decrypt_token_for_auth(auth, &token).unwrap(),
            CORE_PROC_AUTH_TOKEN
        );
    }

    #[test]
    fn node_generated_token_decrypts_in_rust() {
        // Ground truth from the TS crypto stack (tweetnacl + sjcl) over the
        // same fixture auth — proves wire compatibility with the core process.
        let token = std::fs::read_to_string(fixture("node-token.txt")).unwrap();
        assert_eq!(
            decrypt_token_for_auth("fixtureauth0123456789ab", token.trim()).unwrap(),
            CORE_PROC_AUTH_TOKEN
        );
    }

    #[test]
    fn auth_from_json_extracts_auth() {
        assert_eq!(
            auth_from_json_str(r#"{"auth":"abc","key":"k"}"#).unwrap(),
            "abc"
        );
        assert!(auth_from_json_str("{}").is_err());
    }
}
