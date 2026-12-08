import React, {
  useState,
  useEffect,
  useLayoutEffect,
  useRef,
  useCallback,
} from "react";
import { BaseRoutes } from "./routes";
import { Client } from "@core/types";
import {
  dispatchCore,
  fetchState,
  isAlive,
  setBearerToken,
  wsUrl,
} from "@core/lib/core_proc";
import {
  LocalUiState,
  ComponentProps,
  ComponentBaseProps,
  emptyEnvManagerState,
} from "@ui_types";
import { useWindowSize } from "@ui_lib/view";
import { forceRenderStyles } from "typestyle";
import * as styles from "@styles";
import * as R from "ramda";
import ReconnectingWebSocket, {
  Event as WebSocketEvent,
} from "reconnecting-websocket";
import {
  ElectronWindow,
  AvailableClientUpgrade,
  ClientUpgradeProgress,
} from "@core/types/electron";
import { SmallLoader, EnvkeyLogo } from "@images";
import { ClientUpgradesAvailable, ClientUpgradeStatus } from "@ui";
import { forceApplyPatch } from "@core/lib/utils/patch";
import { version } from "../../../../../../src-tauri/tauri.conf.json";
import { style } from "typestyle";
import { ReportError } from "./base";

declare var window: ElectronWindow;

const LOCAL_UI_STATE_KEY = "localUiState";

// Browser mode (web-access-core): without the Tauri bridge the UA-token
// contract cannot be met, so the UI pairs once with the token
// `envk core token` prints and keeps it in sessionStorage for the browsing
// session only (never localStorage).
const isDesktop = !!(window as any).__TAURI_INTERNALS__?.invoke,
  PAIRING_TOKEN_KEY = "envk-core-pairing-token";

const defaultLocalStateWithoutTimestamp: Omit<LocalUiState, "now"> = {
  accountId: undefined,
  loadedAccountId: undefined,
  lastLoadedAccountId: undefined,
  envManager: emptyEnvManagerState,
  selectedCategoryFilter: "all",
  sidebarWidth: styles.layout.SIDEBAR_WIDTH,
  pendingFooterHeight: 0,
};

const PairingForm: React.FC<{
  error: string;
  onSubmit: (token: string) => Promise<void>;
}> = ({ error, onSubmit }) => {
  const [value, setValue] = useState(""),
    [busy, setBusy] = useState(false);

  return (
    <div
      id="preloader"
      className={style({
        opacity: "1 !important",
        pointerEvents: "initial !important" as any,
      })}
    >
      <div className="container">
        <EnvkeyLogo scale={1.7} />
        <form
          className={style({
            marginTop: "30px",
            display: "flex",
            flexDirection: "column",
            alignItems: "center",
          })}
          onSubmit={async (e) => {
            e.preventDefault();
            if (!value.trim() || busy) {
              return;
            }
            setBusy(true);
            await onSubmit(value.trim());
            setBusy(false);
          }}
        >
          <p
            className={style({
              margin: "0 0 4px",
              fontSize: "16px",
              color: "rgba(255,255,255,0.9)",
            })}
          >
            Enter the core-process pairing token
          </p>
          <p
            className={style({
              margin: "0 0 16px",
              fontSize: "13px",
              color: "rgba(255,255,255,0.6)",
            })}
          >
            Run `envk core token` on this machine and paste the value here.
          </p>
          <input
            type="password"
            autoFocus
            value={value}
            onChange={(e) => setValue(e.target.value)}
            placeholder="pairing token"
            className={style({
              width: "320px",
              maxWidth: "80vw",
              padding: "10px 12px",
              fontSize: "14px",
              borderRadius: "4px",
              border: "none",
              outline: "none",
            })}
          />
          <button
            type="submit"
            disabled={busy || !value.trim()}
            className={style({
              marginTop: "16px",
              padding: "8px 32px",
              fontSize: "14px",
              borderRadius: "4px",
              border: "none",
              cursor: "pointer",
            })}
          >
            {busy ? "Pairing..." : "Pair"}
          </button>
          {error ? (
            <p
              className={style({
                margin: "12px 0 0",
                fontSize: "13px",
                color: "#ff9d52",
              })}
            >
              {error}
            </p>
          ) : null}
          </form>
      </div>
    </div>
  );
};

let establishedInitialSocketConnection = false;
let fetchedInitialState = false;

const clientParams: Client.ClientParams<"app"> = {
    clientName: "app",
    clientVersion: version,
  },
  Root: React.FC = () => {
    const storedLocalUiStateJson = localStorage.getItem(LOCAL_UI_STATE_KEY);
    const storedLocalUiState = storedLocalUiStateJson
      ? (JSON.parse(storedLocalUiStateJson) as LocalUiState)
      : undefined;

    const defaultLocalState = {
      ...(storedLocalUiState
        ? R.mergeDeepRight(
            defaultLocalStateWithoutTimestamp,
            storedLocalUiState
          )
        : defaultLocalStateWithoutTimestamp),
      now: Date.now(),
    } as LocalUiState;

    const [coreState, _setCoreState] = useState<Client.State>(),
      coreStateRef = useRef(coreState),
      setCoreStateIfLatest = (state: Client.State, forceUpdate = false) => {
        if (
          // ensure state updates aren't applied out-of-order (can cause rare race conditions)
          forceUpdate ||
          !coreStateRef.current?.lastActiveAt ||
          !state.lastActiveAt ||
          state.lastActiveAt > coreStateRef.current.lastActiveAt
        ) {
          console.log(new Date().toISOString(), "updating core state", {
            bytes: Buffer.byteLength(JSON.stringify(state), "utf8"),
          });
          coreStateRef.current = state;
          _setCoreState(state);
        }
      },
      [uiState, _setLocalUiState] = useState(defaultLocalState),
      uiStateRef = useRef(uiState),
      setLocalUiState = (update: Partial<LocalUiState>) => {
        const updatedState = {
          ...uiStateRef.current,
          ...update,
        };

        window.localStorage.setItem(
          LOCAL_UI_STATE_KEY,
          JSON.stringify({
            ...updatedState,
            envManager: emptyEnvManagerState,
            pendingFooterHeight: 0,
            importStatus: undefined,
            envActionStatus: undefined,
          })
        );

        uiStateRef.current = updatedState;

        _setLocalUiState(updatedState);
      },
      [upgradeRestartLater, setUpgradeRestartLater] = useState(0),
      [availableClientUpgrade, setAvailableClientUpgrade] =
        useState<AvailableClientUpgrade>({}),
      [clientUpgradeProgress, setClientUpgradeProgress] =
        useState<ClientUpgradeProgress>(),
      [upgradeDownloaded, setUpgradeDownloaded] = useState(false),
      [startedUpgrade, setStartedUpgrade] = useState(false),
      [isStartingCore, setIsStartingCore] = useState(false),
      [needsPairing, setNeedsPairing] = useState(false),
      [pairingError, setPairingError] = useState(""),
      [winWidth, winHeight] = useWindowSize(uiState),
      fetchingStateRef = useRef(false),
      queueFetchStateRef = useRef(false),
      updateState = (state: Client.State, forceUpdate = false) => {
        setCoreStateIfLatest(state, forceUpdate);
        const accountId = uiStateRef.current.accountId;
        const loadedAccountId = uiStateRef.current.loadedAccountId;
        if (accountId != loadedAccountId) {
          setLocalUiState({
            loadedAccountId: accountId,
            lastLoadedAccountId: accountId,
          });
        }

        if (accountId != state.uiLastSelectedAccountId) {
          dispatch(
            {
              type: Client.ActionType.SET_UI_LAST_SELECTED_ACCOUNT_ID,
              payload: { selectedAccountId: accountId },
            },
            undefined,
            true
          );
        }

        fetchingStateRef.current = false;
        if (queueFetchStateRef.current) {
          queueFetchStateRef.current = false;
          fetchCoreState();
        }
      },
      fetchCoreState = async (
        params: { forceUpdate?: boolean; keys?: (keyof Client.State)[] } = {}
      ) => {
        const { forceUpdate, keys } = params;

        fetchingStateRef.current = true;
        const accountId = uiStateRef.current.accountId;

        console.log(new Date().toISOString(), "fetching core state", {
          accountId,
        });

        await fetchState(accountId, undefined, keys)
          .then(async (stateOrPartial) => {
            console.log(
              new Date().toISOString(),
              "fetched core state, applying update",
              {
                accountId,
              }
            );
            const res = updateState(
              keys
                ? { ...coreStateRef.current, ...stateOrPartial }
                : stateOrPartial,
              forceUpdate
            );

            console.log(new Date().toISOString(), "applied core state update", {
              accountId,
            });
            return res;
          })
          .catch((err) => {
            console.error("fetchCoreState -> fetchState error", err);
            throw err;
          });
      },
      onSocketFullStateUpdate = (e: WebSocketEvent) => {
        if (e.type == "open") {
          if (!establishedInitialSocketConnection) {
            establishedInitialSocketConnection = true;

            if (!fetchedInitialState) {
              fetchCoreState();
            }
            return;
          }
        }

        if (fetchingStateRef.current) {
          queueFetchStateRef.current = true;
        } else {
          fetchCoreState();
        }
      },
      onSocketMessage = (e: MessageEvent) => {
        (async () => {
          const msg = JSON.parse(e.data) as Client.LocalSocketMessage;
          // console.log("received socket message: ", msg);
          if (msg.type == "update") {
            if (
              !msg.accountId ||
              msg.accountId == uiStateRef.current.accountId
            ) {
              onSocketFullStateUpdate(e);
            }
          } else if (msg.type == "diffs") {
            const newState = R.clone(coreStateRef.current!);
            console.log(
              new Date().toISOString(),
              `received ${msg.diffs.length} socket message diffs`
            );
            forceApplyPatch(newState, msg.diffs);
            console.log(
              new Date().toISOString(),
              `applied socket message diffs`
            );
            setCoreStateIfLatest(newState);
            console.log(new Date().toISOString(), `set new state`);
          } else if (msg.type == "envActionStatus") {
            setLocalUiState({ envActionStatus: msg.status });
          } else if (msg.type == "importStatus") {
            console.log(
              new Date().toISOString(),
              "received import status update:",
              msg.status
            );
            setLocalUiState({ importStatus: msg.status });
          } else {
            console.log(
              new Date().toISOString(),
              "Received unknown socket message for core proc: ",
              e.data
            );
          }
        })();
      },
      dispatch: ComponentProps["dispatch"] = async (
        action,
        hostUrlOverride?: string,
        skipStateUpdate?: true,
        accountId?: string
      ) => {
        console.log(new Date().toISOString(), "dispatch:", action.type);

        const returnFullState =
          action.type == Client.ActionType.REFRESH_SESSION ||
          action.type == Client.ActionType.FETCH_ENVS;

        const res = await dispatchCore(
          action,
          clientParams,
          accountId ?? uiStateRef.current.accountId,
          hostUrlOverride,
          undefined,
          returnFullState
        );

        console.log(new Date().toISOString(), "core result:", action.type);

        let newState: Client.State | undefined;
        if (!skipStateUpdate) {
          if (returnFullState && "state" in res) {
            console.log(
              new Date().toISOString(),
              action.type,
              `received full state response`
            );
            setCoreStateIfLatest(res.state);
            console.log(new Date().toISOString(), "set new state");
          } else if ("diffs" in res && res.diffs && res.diffs.length > 0) {
            console.log(
              new Date().toISOString(),
              action.type,
              `${res.diffs.length} diffs to apply`
            );
            // console.log(res.diffs);
            newState = R.clone(coreStateRef.current!);
            const patchRes = forceApplyPatch(newState, res.diffs);
            console.log(new Date().toISOString(), "applied patch");
            // console.log(patchRes);
            setCoreStateIfLatest(newState);
            console.log(new Date().toISOString(), "set new state");
            // console.log(newState);
          }
        }

        // give state a chance to update
        await new Promise((resolve) => requestAnimationFrame(resolve));

        return {
          ...res,
          state: newState ? newState : coreState,
        } as Client.DispatchResult & { status: number };
      };

    const initLocalSocket = () => {
      const client = new ReconnectingWebSocket(wsUrl(), undefined, {
        debug: true,
      });
      client.addEventListener("open", onSocketFullStateUpdate);
      client.addEventListener("message", onSocketMessage);
      client.addEventListener("error", (e) => {
        console.log("Local socket error:", e);
      });
    };

    // startSession is the point where credentials work and state can flow:
    // desktop reaches it through the UA gate, browser mode through pairing.
    const startSession = () => {
        window.addEventListener("beforeunload", () => {
          console.log(
            new Date().toISOString(),
            "window beforeunload event--disconnecting client"
          );
          if (coreState && !coreState.locked) {
            dispatch({ type: Client.ActionType.DISCONNECT_CLIENT });
          }
        });
        initLocalSocket();
        fetchCoreState({ forceUpdate: true });
      },
      // pairWithToken validates a candidate pairing token against the core
      // (401 -> wrong token: clear storage and show the form again).
      pairWithToken = async (token: string) => {
        setPairingError("");
        setBearerToken(token);
        try {
          const res = (await fetchState()) as any;
          if (res.status === 401) {
            setBearerToken(undefined);
            sessionStorage.removeItem(PAIRING_TOKEN_KEY);
            setPairingError(
              "That token was not accepted. Run `envk core token` again."
            );
            setNeedsPairing(true);
            return;
          }
          sessionStorage.setItem(PAIRING_TOKEN_KEY, token);
          setNeedsPairing(false);
          startSession();
        } catch (err) {
          setBearerToken(undefined);
          setPairingError(
            "Couldn't reach the core process. Start it with `envk core start`, then paste the token."
          );
          setNeedsPairing(true);
        }
      };

    const init = useCallback(
      (n = 0) =>
        (async () => {
          // browser mode pairs through the form below instead of waiting on
          // the UA contract the desktop webview satisfies
          if (!isDesktop) {
            return;
          }

          // ensures we don't start trying to connect to core proc until it's running and the auth token has been retrieved from OS keyring and added to user agent
          if (!navigator.userAgent.startsWith(Client.CORE_PROC_AGENT_NAME)) {
            console.log(
              "navigator.userAgent does not include CORE_PROC_AGENT_NAME"
            );

            if (n == 0 && !(await isAlive(200))) {
              setIsStartingCore(true);
            }

            setTimeout(() => init(n + 1), 300);
            return;
          }

          startSession();
        })(),
      [coreState]
    );

    useEffect(() => {
      init();
    }, [navigator.userAgent]);

    // Browser pairing: reuse a token stored for this session, otherwise show
    // the pairing form.
    useEffect(() => {
      if (isDesktop) {
        return;
      }
      const stored = sessionStorage.getItem(PAIRING_TOKEN_KEY);
      if (stored) {
        pairWithToken(stored);
      } else {
        setNeedsPairing(true);
      }
    }, []);

    useLayoutEffect(() => {
      forceRenderStyles();
    }, []);

    useEffect(() => {
      if (
        uiStateRef.current.accountId &&
        uiStateRef.current.accountId != uiStateRef.current.loadedAccountId
      ) {
        fetchCoreState({ forceUpdate: true });
      }
    }, [uiStateRef.current.accountId, uiStateRef.current.loadedAccountId]);

    useEffect(() => {
      setTimeout(() => {
        const now = Date.now();

        setLocalUiState({ now });

        // prompt for upgrade again if UI is still running after 24 hours
        if (
          upgradeRestartLater &&
          now - upgradeRestartLater > 1000 * 60 * 60 * 24
        ) {
          setUpgradeRestartLater(0);
        }
      }, 60000);
    }, [uiState.now]);

    const upgradeProgressHandler = useCallback(
      (progress: ClientUpgradeProgress) => {
        console.log(new Date().toISOString(), "Root - upgrade progress", {
          progress,
        });
        console.log(new Date().toISOString(), "Root - clientUpgrade progress", {
          clientUpgradeProgress,
        });
        setClientUpgradeProgress(progress);
      },
      [clientUpgradeProgress]
    );

    useEffect(() => {
      if (!window.electron) {
        return; // browser mode: no desktop bridge; upgrades are desktop-only
      }
      window.electron.registerUpgradeProgressHandler(upgradeProgressHandler);
    }, [upgradeProgressHandler]);

    useEffect(() => {
      if (!window.electron) {
        return;
      }
      window.electron.registerUpgradeAvailableHandler((availableUpgrade) => {
        console.log(
          new Date().toISOString(),
          "Root - upgrade available",
          availableUpgrade
        );
        setAvailableClientUpgrade(availableUpgrade);
      });

      window.electron.registerUpgradeErrorHandler(() => {
        console.log(new Date().toISOString(), "Root - upgrade error");
        alert(
          "There was a problem downloading the upgrade. This might mean that a new upgrade is available. Please try again."
        );
        setClientUpgradeProgress(undefined);
        setAvailableClientUpgrade({});
      });

      window.electron.registerUpgradeCompleteHandler(() => {
        console.log(new Date().toISOString(), "Root - upgrade complete");
        setUpgradeDownloaded(true);
      });

      window.electron.registerLostCoreHandler(() => {
        setIsStartingCore(true);
      });

      window.electron.registerStartedCoreHandler(() => {
        setIsStartingCore(false);
      });
    }, []);

    if (!isDesktop && needsPairing) {
      return <PairingForm error={pairingError} onSubmit={pairWithToken} />;
    }

    if (coreState && !isStartingCore) {
      const props: ComponentBaseProps = {
        core: coreState,
        ui: uiState,
        setUiState: setLocalUiState,
        refreshCoreState: fetchCoreState,
        dispatch,
        winWidth,
        winHeight,
        startedUpgrade,
      };

      return (
        <div
          className={
            styles.Root +
            (startedUpgrade
              ? " " +
                style({
                  paddingBottom: styles.layout.DEFAULT_PENDING_FOOTER_HEIGHT,
                })
              : "")
          }
        >
          <div id="content">
            <BaseRoutes {...props} />

            {!R.isEmpty(availableClientUpgrade) &&
            upgradeRestartLater == 0 &&
            !startedUpgrade ? (
              <ClientUpgradesAvailable
                {...props}
                availableClientUpgrade={availableClientUpgrade}
                clientUpgradeProgress={clientUpgradeProgress}
                onRestartLater={() => setUpgradeRestartLater(Date.now())}
                onStartUpgrade={() => {
                  setStartedUpgrade(true);
                  window.electron.downloadAndInstallUpgrades();
                }}
              />
            ) : (
              ""
            )}

            {startedUpgrade ? (
              <ClientUpgradeStatus
                {...props}
                upgradeDownloaded={upgradeDownloaded}
                clientUpgradeProgress={clientUpgradeProgress}
              />
            ) : (
              ""
            )}
          </div>
        </div>
      );
    } else {
      return (
        <div
          id="preloader"
          className={style({
            opacity: "1 !important",
            pointerEvents: "initial !important" as any,
          })}
        >
          <div className="container">
            <EnvkeyLogo scale={1.7} />
            <SmallLoader />

            {isStartingCore ? (
              <p
                className={style({
                  marginTop: "30px",
                  marginBottom: 0,
                  fontSize: "16px",
                  color: "rgba(255,255,255,0.9)",
                })}
              >
                Starting EnvKey core...{" "}
              </p>
            ) : (
              ""
            )}
          </div>
        </div>
      );
    }
  };

export default Root;
