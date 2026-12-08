import "./helpers/dotenv_helper";
import WebSocket from "ws";
import { v4 as uuid } from "uuid";
import { getTestId, getState, dispatch, hostUrl } from "./helpers/test_helper";
import { registerWithEmail } from "./helpers/auth_helper";
import { acceptInvite } from "./helpers/invites_helper";
import { createApp } from "./helpers/apps_helper";
import { createBlock } from "./helpers/blocks_helper";
import { updateEnvs, getEnvironments } from "./helpers/envs_helper";
import { Client, Api } from "@core/types";
import { getAuth, getApiAuthParams } from "@core/lib/client";
import { graphTypes } from "@core/lib/graph";
import * as R from "ramda";

const socketHost = process.env.SOCKET_DOMAIN || hostUrl;

const connect = (
  authParams: ReturnType<typeof getApiAuthParams> | object
): Promise<WebSocket> =>
  new Promise((resolve, reject) => {
    const ws = new WebSocket("wss://" + socketHost, {
      headers: { authorization: JSON.stringify(authParams) },
      timeout: 5000,
    });
    ws.once("open", () => resolve(ws));
    ws.once("error", reject);
  });

const waitForMessage = (ws: WebSocket, timeoutMs = 5000): Promise<string> =>
  new Promise((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error("timed out waiting for a socket message")),
      timeoutMs
    );
    ws.once("message", (data) => {
      clearTimeout(timer);
      resolve(data.toString());
    });
  });

const waitForClose = (ws: WebSocket, timeoutMs = 5000): Promise<number> =>
  new Promise((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error("timed out waiting for the socket to close")),
      timeoutMs
    );
    ws.once("close", (code) => {
      clearTimeout(timer);
      resolve(code);
    });
  });

describe("websocket server", () => {
  test("device org updates, envkey batch messages, forbidden handshake", async () => {
    const email = `success+${getTestId()}@simulator.amazonses.com`;
    const { userId: ownerId } = await registerWithEmail(email);
    let state = getState(ownerId);

    const { id: appId } = await createApp(ownerId, "Socket App");

    // invite + accept a second user: its device socket should see the owner's
    // org updates
    const { orgRoles } = graphTypes(state.graph);
    const basicRole = R.indexBy(R.prop("name"), orgRoles)["Basic User"];
    await dispatch(
      {
        type: Client.ActionType.INVITE_USERS,
        payload: [
          {
            user: {
              firstName: "Socket",
              lastName: "User",
              email: `success+ws${getTestId()}@simulator.amazonses.com`,
              provider: <const>"email",
              uid: `success+ws${getTestId()}@simulator.amazonses.com`,
              orgRoleId: basicRole.id,
            },
          },
        ],
      },
      ownerId
    );
    state = getState(ownerId);
    const inviteParams = state.generatedInvites.slice(-1)[0];
    await acceptInvite(inviteParams);
    const inviteeId = inviteParams.user.id;

    const ownerAuth = getAuth<Client.ClientUserAuth>(getState(ownerId), ownerId)!;
    const inviteeAuth = getAuth<Client.ClientUserAuth>(
      getState(inviteeId),
      inviteeId
    )!;

    const ownerSocket = await connect(getApiAuthParams(ownerAuth));
    const inviteeSocket = await connect(getApiAuthParams(inviteeAuth));

    // the acting device is skipped; the other user's device gets the JSON update
    let ownerReceived = false;
    ownerSocket.on("message", () => (ownerReceived = true));
    const updatePromise = waitForMessage(inviteeSocket);
    await createBlock(ownerId, "Socket Block");
    const update = JSON.parse(await updatePromise);
    expect(update).toEqual({
      actionTypes: [Api.ActionType.CREATE_BLOCK],
      actorId: ownerId,
    });
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(ownerReceived).toBeFalse();

    // an envkey socket receives "{index}|{totalConnections}" when its data changes
    state = getState(ownerId);
    const [development] = getEnvironments(ownerId, appId);
    await dispatch(
      {
        type: Client.ActionType.CREATE_LOCAL_KEY,
        payload: {
          appId,
          name: "Socket Key",
          environmentId: development.id,
        },
      },
      ownerId
    );
    const generated = Object.values(getState(ownerId).generatedEnvkeys).slice(-1)[0];
    const connectionId = uuid();
    const envkeySocket = await connect({
      type: "fetchEnvkeySocketAuthParams",
      envkeyIdPart: generated.envkeyIdPart,
      connectionId,
    });
    const envkeyMessage = waitForMessage(envkeySocket);
    await updateEnvs(ownerId, appId);
    expect(await envkeyMessage).toBe("0|1");

    // bad auth: upgrade completes, then the server closes with 4001
    const forbidden = await connect({
      type: "tokenAuthParams",
      orgId: ownerAuth.orgId,
      userId: ownerId,
      deviceId: ownerAuth.deviceId,
      token: "wrong-token",
    });
    expect(await waitForClose(forbidden)).toBe(4001);

    ownerSocket.close();
    inviteeSocket.close();
    envkeySocket.close();
  });
});
