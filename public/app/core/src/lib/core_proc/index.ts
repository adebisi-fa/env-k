import { Client } from "../../types";
import crossFetch, { FetchRequestInit } from "../utils/cross_fetch";
import { toSearchParams } from "../utils/url";
import { v4 as uuid } from "uuid";

export const clientId = uuid(), // unique per client (ephemeral)
  CORE_PROC_MAIN_PORT = "19047",
  CORE_PROC_WS_PORT = "19048",
  CORE_PROC_STATUS_PORT = "19049";

// Bearer mode (web-access-core): a browser-hosted UI cannot set the
// EnvKey-Client User-Agent, so it pairs once with the token `envk core token`
// prints and presents it as Authorization: Bearer (HTTP) and ?token= (WS).
// Desktop/CLI never call setBearerToken, keeping the UA path byte-identical.
let bearerToken: string | undefined;
export const setBearerToken = (token?: string) => {
  bearerToken = token;
};
export const wsUrl = () =>
  `ws://localhost:${CORE_PROC_WS_PORT}${
    bearerToken ? "?token=" + encodeURIComponent(bearerToken) : ""
  }`;

export const coreMethod = async (
    method: string,
    encryptedAuthToken?: string,
    args?: FetchRequestInit,
    query?: Record<string, string | string[]>,
    isStatusMethod = false
  ) => {
    const port = isStatusMethod ? CORE_PROC_STATUS_PORT : CORE_PROC_MAIN_PORT;

    return crossFetch(
      `http://localhost:${port}/${method}${
        query ? "?" + toSearchParams(query) : ""
      }`,
      {
        ...(args ?? {}),
        headers: {
          ...(args?.headers ?? {}),
          // in the browser / electron, user-agent is set via args to browser process
          // so this only applies on node
          ...(typeof window == "undefined" && encryptedAuthToken
            ? {
                "User-Agent": `${Client.CORE_PROC_AGENT_NAME}|Node|${encryptedAuthToken}`,
              }
            : {}),
          // bearer mode (browser pairing); never set in desktop/CLI flows, so
          // their requests stay byte-identical
          ...(bearerToken ? { Authorization: `Bearer ${bearerToken}` } : {}),
        },
      }
    );
  },
  coreMethodJson = <T extends {}>(
    method: string,
    encryptedAuthToken?: string,
    args?: FetchRequestInit,
    query?: Record<string, string | string[]>
  ) =>
    coreMethod(method, encryptedAuthToken, args, query).then(
      (res) =>
        res
          .json()
          .then((json) => ({ ...json, status: res.status })) as Promise<T>
    ),
  isAlive = (timeout?: number, useStatusPort = true): Promise<string | false> =>
    coreMethod(
      "alive",
      undefined,
      { timeout: timeout ?? 10000 },
      undefined,
      useStatusPort
    )
      .then((res) => {
        if (!res.ok) {
          return useStatusPort ? isAlive(timeout, false) : false;
        }

        return res.json().then((json) => json.cliVersion);
      })
      .catch((err) => {
        return useStatusPort ? isAlive(timeout, false) : false;
      }),
  stop = async () => {
    try {
      const res = await coreMethod("stop", undefined, { timeout: 2000 });

      if (!res.ok) {
        return false;
      }
    } catch (err) {
      return false;
    }

    let elapsed = 0;
    const maxWait = 7000;
    const start = Date.now();
    while (await isAlive(200)) {
      elapsed = Date.now() - start;
      if (elapsed > maxWait) {
        return false;
      }
      await new Promise((resolve) => setTimeout(resolve, 20));
    }

    return true;
  },
  fetchState = (
    accountIdOrCliKey?: string,
    encryptedAuthToken?: string,
    keys?: (keyof Client.State)[]
  ) =>
    coreMethodJson<Client.State>("state", encryptedAuthToken, undefined, {
      clientId,
      ...(accountIdOrCliKey ? { accountIdOrCliKey } : {}),
      ...(keys ? { keys: keys as string[] } : {}),
    }),
  dispatchCore = async <
    T extends Client.Action.EnvkeyAction,
    ReturnFullStateType extends boolean = false
  >(
    action: Client.Action.DispatchAction<T>,
    clientParams: Client.ClientParams<"cli" | "app">,
    accountIdOrCliKey: string | undefined,
    hostUrlOverride?: string,
    encryptedAuthToken?: string,
    returnFullState?: ReturnFullStateType
  ) =>
    coreMethodJson<Client.CoreDispatchResult<ReturnFullStateType>>(
      "action",
      encryptedAuthToken,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          action,
          context: {
            client: clientParams,
            accountIdOrCliKey,
            clientId,
            hostUrl: hostUrlOverride,
          },
          returnFullState,
        }),
      },
      undefined
    );
