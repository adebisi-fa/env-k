package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	actionRefreshSession = "envkey/client/REFRESH_SESSION"
	actionFetchEnvs      = "envkey/client/FETCH_ENVS"
	actionUpdateEntryVal = "envkey/client/UPDATE_ENTRY_VAL"
	actionCommitEnvs     = "envkey/client/COMMIT_ENVS"
	actionSetUIURL       = "envkey/client/SET_UI_LAST_SELECTED_URL"
)

type actionKind int

const (
	actionClient actionKind = iota
	actionAsync
)

type actionSpec struct {
	kind            actionKind
	loggableType    string
	loggableType2   string
	graphAction     bool
	unauthenticated bool
	// envParams merges the proposer actions' (empty) config-envelope fields
	// into the POST body: payload = {...payload, keys: {}, blobs: {}}.
	envParams bool
	// skipRootReplacements mirrors skipProcessRootPubkeyReplacements.
	skipRootReplacements bool
}

// recordedActionSubset is the dispatch table for task 4.2. Anything else gets
// the documented not-implemented response instead of an invented handler.
var recordedActionSubset = map[string]actionSpec{
	actionSetUIURL:           {kind: actionClient},
	actionUpdateEntryVal:     {kind: actionClient},
	actionClearLogs:          {kind: actionClient},
	actionClearOrphanedBlobs: {kind: actionAsync},
	actionRefreshSession:     {kind: actionClient},
	actionFetchEnvs:          {kind: actionAsync},
	actionCommitEnvs:         {kind: actionAsync},
	actionFetchLogs:          {kind: actionAsync},
	// Tier A (port-cli-to-go §7.1): TS apiRequestActions with NO state
	// producers and no graphProposer — the action is a straight authenticated
	// forward, and the response's graph/diffs replaces/merges the account
	// graph (handler.ts:766-807). loggableType/graphAction extracted from the
	// TS registration beside the wire name. bulkDispatchOnly actions
	// (app-user grants, block connect/disconnect) stay 501 — dispatched only
	// inside BULK_GRAPH_ACTION, which is tier C.
	"envkey/api/CLOUD_BILLING_CANCEL_SUBSCRIPTION":          {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CLOUD_BILLING_SUBSCRIBE_PRODUCT":            {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CLOUD_BILLING_UPDATE_PAYMENT_METHOD":        {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CLOUD_BILLING_UPDATE_SETTINGS":              {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CLOUD_BILLING_UPDATE_SUBSCRIPTION_QUANTITY": {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_APP":                                 {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_BLOCK":                               {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_ENVIRONMENT":                         {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/CREATE_CLI_USER":                            {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_LOCAL_KEY":                           {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_RECOVERY_KEY":                        {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_SCIM_PROVISIONING_PROVIDER":          {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_SERVER":                              {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/DELETE_BLOCK":                               {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/DELETE_CLI_USER":                            {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/DELETE_EXTERNAL_AUTH_PROVIDER":              {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/DELETE_LOCAL_KEY":                           {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/DELETE_SERVER":                              {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REVOKE_INVITE":                              {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/SELF_HOSTED_RESYNC_FAILOVER":                {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/FORGET_DEVICE":                              {kind: actionAsync, loggableType: "authAction", graphAction: false},
	"envkey/api/LIST_INVITABLE_SCIM_USERS":                  {kind: actionAsync, loggableType: "authAction", graphAction: false},
	"envkey/api/RBAC_CREATE_ENVIRONMENT_ROLE":               {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RBAC_DELETE_ENVIRONMENT_ROLE":               {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RBAC_REORDER_ENVIRONMENT_ROLES":             {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE":               {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS":      {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REENCRYPT_ENVS":                             {kind: actionAsync, loggableType: "orgAction", graphAction: true, skipRootReplacements: true},
	"envkey/api/RENAME_APP":                                 {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RENAME_BLOCK":                               {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RENAME_CLI_USER":                            {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/RENAME_USER":                                {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REORDER_BLOCKS":                             {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REVOKE_DEVICE":                              {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REVOKE_DEVICE_GRANT":                        {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REVOKE_KEY":                                 {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/SET_APP_ALLOWED_IPS":                        {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_APP_SETTINGS":                        {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_BLOCK_SETTINGS":                      {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_ENVIRONMENT_SETTINGS":                {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/REVOKE_TRUSTED_PUBKEYS":                     {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_ENVS":                                {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_LICENSE":                             {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_ORG_SAML_SETTINGS":                   {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_SCIM_PROVISIONING_PROVIDER":          {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	// Tier B (port-cli-to-go §7.2): apiRequestActions whose only custom
	// behavior is status/error producers (proxiedActions in
	// clientactions.go). loggableType/graphAction from the TS registration.
	"envkey/api/RENAME_ORG":          {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPDATE_ORG_SETTINGS": {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/SET_ORG_ALLOWED_IPS": {kind: actionAsync, loggableType: "orgAction", loggableType2: "updateFirewallAction", graphAction: true},
	"envkey/api/REMOVE_FROM_ORG":     {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/DELETE_ORG":          {kind: actionAsync, loggableType: "authAction", loggableType2: "orgAction", graphAction: true},
	"envkey/api/FETCH_ORG_STATS":     {kind: actionAsync, loggableType: "authAction"},
	// Sign-in happens before a token exists; the API marks both handlers
	// authenticated: false (api email_verifications.ts), so forward unauth.
	"envkey/api/CHECK_EMAIL_TOKEN_VALID":            {kind: actionAsync, loggableType: "hostAction", unauthenticated: true},
	"envkey/api/CREATE_EMAIL_VERIFICATION":          {kind: actionAsync, loggableType: "hostAction", unauthenticated: true},
	"envkey/api/CLOUD_BILLING_CHECK_PROMOTION_CODE": {kind: actionAsync, loggableType: "authAction", loggableType2: "billingAction"},
	"envkey/api/CLOUD_BILLING_FETCH_INVOICES":       {kind: actionAsync, loggableType: "authAction", loggableType2: "billingAction"},
	"envkey/api/CLOUD_BILLING_LOAD_PRODUCTS":        {kind: actionAsync, loggableType: "hostAction", unauthenticated: true},
	"envkey/api/GET_EXTERNAL_AUTH_PROVIDERS":        {kind: actionAsync, loggableType: "authAction"},
	"envkey/api/CREATE_ORG_SAML_PROVIDER":           {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/CREATE_GROUP":                       {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/UPGRADE_SELF_HOSTED":                {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	actionSignOut:                                   {kind: actionAsync},
	// Tier B state-only client actions (stateOnlyActions in clientactions.go).
	"envkey/client/SET_UI_LAST_SELECTED_ACCOUNT_ID":  {kind: actionClient},
	"envkey/client/SET_DEFAULT_DEVICE_NAME":          {kind: actionClient},
	"envkey/client/SELECT_DEFAULT_ACCOUNT":           {kind: actionClient},
	"envkey/client/SKIP_SELF_HOSTED_UPGRADE_FOR_NOW": {kind: actionClient},
	"envkey/client/CLEAR_THROTTLE_ERROR":             {kind: actionClient},
	"envkey/client/CLEAR_GENERATED_CLI_USERS":        {kind: actionClient},
	"envkey/client/CLEAR_GENERATED_DEVICE_GRANTS":    {kind: actionClient},
	"envkey/client/CLEAR_GENERATED_INVITES":          {kind: actionClient},
	"envkey/client/CLEAR_GENERATED_ENVKEY":           {kind: actionClient},
	"envkey/client/CLEAR_ALL_GENERATED_ENVKEYS":      {kind: actionClient},
	"envkey/client/CLEAR_GENERATED_RECOVERY_KEY":     {kind: actionClient},
	"envkey/client/RESET_INVITE":                     {kind: actionClient},
	"envkey/client/RESET_DEVICE_GRANT":               {kind: actionClient},
	"envkey/client/RESET_RECOVERY_KEY":               {kind: actionClient},
	"envkey/client/RESET_EMAIL_VERIFICATION":         {kind: actionClient},
	"envkey/client/RESET_EXTERNAL_AUTH":              {kind: actionClient},
	"envkey/client/RESET_ORG_IMPORT":                 {kind: actionClient},
	"envkey/client/ADD_PENDING_INVITE":               {kind: actionClient},
	"envkey/client/EDIT_PENDING_INVITE":              {kind: actionClient},
	"envkey/client/REMOVE_PENDING_INVITE":            {kind: actionClient},
	"envkey/client/DISCONNECT_CLIENT":                {kind: actionClient},
	"envkey/client/RESET_ENVS":                       {kind: actionClient},
	// Env editor entry + row actions (entryactions.go).
	"envkey/client/CREATE_ENTRY":       {kind: actionClient},
	"envkey/client/UPDATE_ENTRY":       {kind: actionClient},
	"envkey/client/REMOVE_ENTRY":       {kind: actionClient},
	"envkey/client/CREATE_ENTRY_ROW":   {kind: actionClient},
	"envkey/client/UPDATE_ENTRY_ROW":   {kind: actionClient},
	"envkey/client/REMOVE_ENTRY_ROW":   {kind: actionClient},
	"envkey/client/IMPORT_ENVIRONMENT": {kind: actionClient},
	"envkey/client/REVERT_ENVIRONMENT": {kind: actionClient},
	// Device security (deviceactions.go).
	"envkey/client/SET_DEVICE_PASSPHRASE":   {kind: actionClient},
	"envkey/client/CLEAR_DEVICE_PASSPHRASE": {kind: actionClient},
	"envkey/client/SET_DEVICE_LOCKOUT":      {kind: actionClient},
	"envkey/client/CLEAR_DEVICE_LOCKOUT":    {kind: actionClient},
	"envkey/client/UNLOCK_DEVICE":           {kind: actionClient},
	"envkey/client/LOCK_DEVICE":             {kind: actionClient},
	"envkey/client/INIT_DEVICE":             {kind: actionClient},
	"envkey/client/FORGET_DEVICE":           {kind: actionAsync},
	// Fork-local: repoint one stored account at a different API host.
	actionSetAccountHost: {kind: actionClient},
	// Misc offline tier (clientactions.go).
	"envkey/client/INTEGRATIONS_VANTA_RESET_EXTERNAL_AUTH": {kind: actionClient},
	"envkey/client/RESET_V1_UPGRADE":                       {kind: actionClient},
	"envkey/client/DECRYPT_ORG_ARCHIVE":                    {kind: actionClient},
	"envkey/client/REGISTER":                               {kind: actionAsync},
	"envkey/client/CREATE_SESSION":                         {kind: actionAsync},
	"envkey/client/AUTHENTICATE_CLI_KEY":                   {kind: actionAsync},
	// Bulk grant actions (grants.go, task 7.3b).
	"envkey/client/GRANT_APPS_ACCESS":            {kind: actionAsync},
	"envkey/client/CONNECT_BLOCKS":               {kind: actionAsync},
	"envkey/client/CREATE_GROUP_MEMBERSHIPS":     {kind: actionAsync},
	"envkey/client/UPDATE_USER_ROLES":            {kind: actionAsync},
	"envkey/client/RBAC_UPDATE_ENVIRONMENT_ROLE": {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	// Keyable keygen (keyables.go, task 7.3c).
	"envkey/client/CREATE_SERVER":                {kind: actionAsync},
	"envkey/client/CREATE_LOCAL_KEY":             {kind: actionAsync},
	"envkey/client/GENERATE_KEY":                 {kind: actionAsync},
	"envkey/client/PROCESS_REVOCATION_REQUESTS":  {kind: actionAsync},
	"envkey/client/INVITE_USERS":                 {kind: actionAsync},
	"envkey/client/APPROVE_DEVICES":              {kind: actionAsync},
	"envkey/client/CREATE_RECOVERY_KEY":          {kind: actionAsync},
	"envkey/client/CREATE_APP":                   {kind: actionAsync},
	"envkey/client/CREATE_BLOCK":                 {kind: actionAsync},
	"envkey/client/START_V1_UPGRADE":             {kind: actionAsync},
	"envkey/client/RBAC_CREATE_ENVIRONMENT_ROLE": {kind: actionAsync},
	// Invite/device-grant lifecycle (lifecycle.go, task 7.3c).
	"envkey/client/LOAD_INVITE":         {kind: actionAsync},
	"envkey/client/ACCEPT_INVITE":       {kind: actionAsync},
	"envkey/client/LOAD_DEVICE_GRANT":   {kind: actionAsync},
	"envkey/client/ACCEPT_DEVICE_GRANT": {kind: actionAsync},
	// External auth (externalauth.go, task 7.3e).
	actionCreateExternalAuthSessionForLogin:  {kind: actionAsync},
	actionCreateExternalAuthSessionForInvite: {kind: actionAsync},
	"envkey/client/LOAD_RECOVERY_KEY":        {kind: actionAsync},
	"envkey/client/REDEEM_RECOVERY_KEY":      {kind: actionAsync},
	"envkey/client/CREATE_CLI_USER":          {kind: actionAsync},
	"envkey/client/EXPORT_ENVIRONMENT":       {kind: actionAsync},
	"envkey/client/EXPORT_ORG":               {kind: actionAsync},
	"envkey/client/REENCRYPT_ENVS":           {kind: actionAsync},
	"envkey/client/IMPORT_ORG":               {kind: actionAsync},
	// Import phase markers (importorg.go).
	"envkey/api/STARTED_ORG_IMPORT":  {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	"envkey/api/FINISHED_ORG_IMPORT": {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	// RENAME_GROUP: unregistered in the TS core but a plain graph POST on the
	// API (api/net.ts:1280); the UI dispatches it, so answer it honestly.
	"envkey/api/RENAME_GROUP": {kind: actionAsync, loggableType: "orgAction", graphAction: true},
	// CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE: hostAction, unauthenticated
	// (billing.ts:159-171) with status producers.
	"envkey/api/CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE": {kind: actionAsync, loggableType: "hostAction", unauthenticated: true},
	// Revocation proposers (port-cli-to-go §7.3a): the graphProposer is
	// local-only; revocations make the key-set diff empty, so the wire body is
	// the payload plus an empty config envelope. Client-side rotation is not
	// part of these actions (the server flags reencryptionRequiredAt and
	// REENCRYPT_ENVS handles it).
	"envkey/api/DELETE_APP":              {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/DELETE_APP_USER_GROUP":   {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/DELETE_ENVIRONMENT":      {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/DELETE_GROUP":            {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/CREATE_GROUP_MEMBERSHIP": {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/DELETE_GROUP_MEMBERSHIP": {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/DISCONNECT_BLOCK":        {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
	"envkey/api/REMOVE_APP_ACCESS":       {kind: actionAsync, loggableType: "orgAction", graphAction: true, envParams: true},
}

func decodeRequestBody(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var body map[string]any
	if err := dec.Decode(&body); err != nil {
		return nil, err
	}
	return body, nil
}

// handleState implements GET /state: merge the proc/client/account slices,
// return the pre-FETCHED_CLIENT_STATE snapshot, then bump lastActiveAt exactly
// like the TS route (the response intentionally excludes the new timestamp).
func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	store := s.store
	if store == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Error: Redux store is not defined."})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	// server.ts checks isLocked() before the redux-store and clientId checks;
	// a locked device returns Client.lockedState (no 400 for a missing clientId).
	if locked, _ := store.proc["locked"].(bool); locked {
		writeJSON(w, http.StatusOK, lockedSnapshot(store))
		return
	}

	clientID := r.URL.Query().Get("clientId")
	if clientID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Error: Missing clientId query parameter"})
		return
	}
	accountID := r.URL.Query().Get("accountIdOrCliKey")

	snapshot := store.snapshot(clientID, accountID)
	if keys, ok := r.URL.Query()["keys"]; ok && len(keys) > 0 {
		subset := map[string]any{}
		for _, key := range keys {
			if value, exists := snapshot[key]; exists {
				subset[key] = value
			}
		}
		snapshot = subset
	}

	// FETCHED_CLIENT_STATE: a client action dispatched with getContext()
	// (clientId "core", no account), so only proc.lastActiveAt moves.
	store.touch("", "core", nowMillis())
	writeJSON(w, http.StatusOK, snapshot)
}

func lockedSnapshot(store *stateStore) map[string]any {
	// Client.lockedState = { ...defaultProcState, locked: true }; undefined
	// defaults are dropped by JSON. accountStates/clientStates stay present.
	out := cloneMap(store.defaults.Proc)
	out["locked"] = true
	return out
}

// handleAction implements POST /action for the recorded action subset.
func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad request."})
		return
	}
	body, err := decodeRequestBody(raw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad request."})
		return
	}
	action := asMap(body["action"])
	ctx := asMap(body["context"])
	if action == nil || ctx == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "Bad request. Requires 'action' and 'context' in post body.",
		})
		return
	}
	actionType := asString(action["type"])
	// Keep the raw payload: bulk actions (APPROVE_DEVICES, INVITE_USERS,
	// GRANT_APPS_ACCESS, ...) carry array payloads; coercing to a map turned
	// them into {} and the bulk builders silently posted null payloads.
	payloadAny := action["payload"]
	payload := asMap(payloadAny)
	if payload == nil {
		payload = map[string]any{}
	}
	client := asMap(ctx["client"])
	clientID := asString(ctx["clientId"])
	accountID := asString(ctx["accountIdOrCliKey"])
	returnFullState, _ := body["returnFullState"].(bool)

	// server.ts:452 OPEN_URL shortcut — runs before the locked check and the
	// subset gate; opens the URL in the default browser, no state touched.
	if actionType == actionOpenURL {
		openExternalURL(asString(payload["url"]))
		writeJSON(w, http.StatusMovedPermanently, map[string]any{"success": true})
		return
	}

	store := s.store
	if store == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Error: Redux store is not defined."})
		return
	}

	store.mu.Lock()
	var wsMsg map[string]any
	// Defer order (LIFO): unlock first, then broadcast outside the state lock.
	defer func() {
		if wsMsg == nil || s.ws == nil {
			return
		}
		if sent := s.ws.broadcast(wsMsg); sent > 0 {
			s.cfg.Logf("websocket: %s broadcast to %d client(s)", wsMsg["type"], sent)
		}
	}()
	actionSucceeded := false
	// Defer order (LIFO): unlock, then reconcile org sockets outside the state
	// lock, then broadcast the local diff.
	defer func() {
		if actionSucceeded && s.orgSockets != nil {
			s.orgSockets.resolve(true)
		}
	}()
	defer store.mu.Unlock()

	// Apply context.hostUrl while the dispatch lock is held; this defer runs
	// before the unlock above.
	if host := asString(ctx["hostUrl"]); host != "" {
		if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
			host = "https://" + host
		}
		oldHost := store.hostOverride
		store.hostOverride = host
		defer func() { store.hostOverride = oldHost }()
	}

	unlockedNow := false
	if locked, _ := store.proc["locked"].(bool); locked {
		// server.ts:458-500 locked-device special cases: UNLOCK_DEVICE
		// decrypts the wrapped key; INIT_DEVICE force-reinitializes it
		// (initReduxStore(true)); everything else stays 403.
		switch actionType {
		case actionUnlockDevice:
			if err := store.unlockDevice(asString(payload["passphrase"])); err != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
				return
			}
			unlockedNow = true
		case actionLoadRecoveryKey, actionInitDevice:
			// TS server.ts:469-490 re-initializes the locked device before
			// handling LOAD_RECOVERY_KEY (and INIT_DEVICE).
			if err := store.initDeviceKey(""); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			unlockedNow = true
		default:
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "Error: EnvKey is LOCKED. Can only receive UNLOCK_DEVICE, INIT_DEVICE, or LOAD_RECOVERY_KEY actions.",
			})
			return
		}
	} else if actionType == actionUnlockDevice {
		// server.ts:502-506
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "Error: Device isn't locked."})
		return
	}

	if _, ok := recordedActionSubset[actionType]; !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error": "Not implemented: action " + actionType + " is outside the recorded UI-session subset.",
			"code":  "not_implemented",
		})
		return
	}
	spec := recordedActionSubset[actionType]

	// server.ts:529 initialClientState: a device unlocked by this very request
	// diffs against Client.lockedState, so the UI's locked screen converges to
	// the full state through the response diffs.
	beforeRaw, err := deepCopyJSON(lockedSnapshot(store))
	if !unlockedNow {
		beforeRaw, err = deepCopyJSON(store.snapshot(clientID, accountID))
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Error: Redux store is not defined."})
		return
	}
	before := asMap(beforeRaw)
	store.ensureAccount(accountID)
	now := nowMillis()
	store.touch(accountID, clientID, now)

	var resultAction map[string]any
	var successPayload any
	var actionErr error
	// resultAccountID is the account the success-state snapshot is computed
	// for: TS successAccountIdFn (REGISTER) rebinds the dispatch context to
	// the new account, so its graph/trustedRoot land in the response diffs.
	resultAccountID := accountID

	switch actionType {
	case actionSetAccountHost:
		successPayload, actionErr = store.setAccountHost(accountID, asString(payload["hostUrl"]))
		resultAction = successAction(actionType, action, successPayload)
	case actionSetUIURL:
		setOrDelete(store.proc, "uiLastSelectedUrl", payload["url"])
		resultAction = action
	case actionUpdateEntryVal:
		if err := store.updateEntryVal(accountID, payload, now, client, s.api); err != nil {
			actionErr = err
		}
		resultAction = action
	case actionClearOrphanedBlobs:
		store.clearOrphanedBlobs(accountID)
		resultAction = successAction(actionType, action, nil)
	case actionClearLogs:
		store.clearLogs(clientID)
		resultAction = action
	case actionRefreshSession:
		successPayload, actionErr = store.refreshAccountSession(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionFetchEnvs:
		successPayload, actionErr = store.fetchEnvs(accountID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionFetchLogs:
		successPayload, actionErr = store.fetchLogs(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionCommitEnvs:
		if dryRun, _ := payload["dryRun"].(bool); dryRun {
			successPayload, actionErr = store.inheritanceRepairReport(accountID, payload)
		} else {
			actionErr = store.commitEnvs(accountID, payload, client, s.api)
		}
		resultAction = successAction(actionType, action, successPayload)
	case actionSignOut:
		store.signOut(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, nil)
	case actionSetDevicePassphrase:
		actionErr = store.setDevicePassphrase(payload, now)
		resultAction = action
	case actionClearDevicePassphrase:
		actionErr = store.clearDevicePassphrase(now)
		resultAction = action
	case actionSetDeviceLockout:
		store.setDeviceLockout(payload)
		resultAction = action
	case actionClearDeviceLockout:
		store.clearDeviceLockout()
		resultAction = action
	case actionInitDevice:
		store.initDeviceProducer(now)
		resultAction = action
	case actionUnlockDevice:
		// Reached only after the locked path unlocked the device above.
		store.proc["unlockedAt"] = now
		resultAction = action
	case actionLockDevice:
		// server.ts:520 LOCK_DEVICE special case: 422 without a passphrase,
		// then the response is Client.lockedState, not the diff envelope.
		if requires, _ := store.proc["requiresPassphrase"].(bool); !requires {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": "Error: Cannot lock device if no passphrase is set.",
			})
			return
		}
		if err := store.lockDeviceLocked(); err != nil {
			actionErr = err
			break
		}
		s.persister.notify()
		if s.ws != nil {
			s.ws.broadcast(map[string]any{"type": "update"})
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "state": lockedSnapshot(store)})
		return
	case actionForgetDevice:
		store.forgetDevice(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, nil)
	case actionCreateEntry, actionUpdateEntry, actionRemoveEntry:
		actionErr = store.entryAction(accountID, actionType, payload, now, client, s.api)
		resultAction = action
	case actionCreateEntryRow, actionUpdateEntryRow, actionRemoveEntryRow:
		actionErr = store.rowAction(accountID, actionType, payload, now, client, s.api)
		resultAction = action
	case actionImportEnvironment:
		actionErr = store.importEnvironment(accountID, payload, now, client, s.api)
		resultAction = action
	case actionRevertEnvironment:
		actionErr = store.revertEnvironment(accountID, payload, now, client, s.api)
		resultAction = action
	case actionDecryptOrgArchive:
		successPayload, actionErr = store.decryptOrgArchive(accountID, payload)
		resultAction = successAction(actionType, action, successPayload)
	case actionGrantAppsAccess, actionConnectBlocks, actionCreateGroupMemberships, actionUpdateUserRoles:
		successPayload, actionErr = store.bulkGrant(accountID, actionType, asSlice(payloadAny), client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionUpdateEnvironmentRole:
		actionErr = store.updateEnvironmentRole(accountID, clientID, payload, client, s.api, now)
		resultAction = action
	case actionCreateServer, actionCreateLocalKey:
		successPayload, actionErr = store.createKeyableParent(accountID, clientID, actionType, payload, client, s.api, now)
		resultAction = successAction(actionType, action, successPayload)
	case actionGenerateKey:
		successPayload, actionErr = store.generateKey(accountID, clientID, payload, client, s.api, now)
		resultAction = successAction(actionType, action, successPayload)
	case actionProcessRevocationRequests:
		successPayload, actionErr = store.processRevocationRequests(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionInviteUsers:
		successPayload, actionErr = store.bulkInvites(accountID, clientID, asSlice(payloadAny), client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionApproveDevices:
		successPayload, actionErr = store.bulkApproveDevices(accountID, clientID, asSlice(payloadAny), client, s.api, now)
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateRecoveryKey:
		successPayload, actionErr = store.createRecoveryKey(accountID, clientID, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateBlock:
		successPayload, actionErr = store.createBlockInitialized(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateEnvironmentRole:
		successPayload, actionErr = store.createEnvironmentRoleInitialized(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionLoadInvite:
		successPayload, actionErr = store.loadKeyable(inviteFlow, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionAcceptInvite:
		successPayload, actionErr = store.acceptKeyable(inviteFlow, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionLoadDeviceGrant:
		successPayload, actionErr = store.loadKeyable(deviceGrantFlow, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionAcceptDeviceGrant:
		successPayload, actionErr = store.acceptKeyable(deviceGrantFlow, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionLoadRecoveryKey:
		successPayload, actionErr = store.loadRecoveryKey(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionRedeemRecoveryKey:
		successPayload, actionErr = store.redeemRecoveryKey(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateCliUser:
		successPayload, actionErr = store.createCliUser(accountID, clientID, payload, client, s.api, now)
		resultAction = successAction(actionType, action, successPayload)
	case actionExportEnvironment:
		actionErr = store.writeEnvironmentExport(accountID, payload)
		resultAction = successAction(actionType, action, nil)
	case actionExportOrg:
		successPayload, actionErr = store.exportOrg(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionReencryptEnvs:
		successPayload, actionErr = store.reencryptEnvs(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionImportOrg:
		successPayload, actionErr = store.importOrg(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateApp:
		successPayload, actionErr = store.createAppInitialized(accountID, clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionStartV1Upgrade:
		successPayload, actionErr = store.startV1Upgrade(accountID, clientID, payload, client, s.api, s.backgroundStateUpdate)
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateExternalAuthSessionForLogin:
		actionErr = store.createExternalAuthSessionForLogin(accountID, clientID, payload, client, s.api, s.done, s.backgroundStateUpdate)
		resultAction = successAction(actionType, action, nil)
	case actionCreateExternalAuthSessionForInvite:
		actionErr = store.createExternalAuthSessionForInvite(clientID, payload, client, s.api, s.done, s.backgroundStateUpdate)
		resultAction = successAction(actionType, action, nil)
	case actionRegister:
		successPayload, actionErr = store.register(clientID, payload, client, s.api)
		if actionErr == nil {
			resultAccountID = asString(asMap(successPayload)["userId"])
		}
		resultAction = successAction(actionType, action, successPayload)
	case actionCreateSession:
		if sessionAccountID := asString(payload["accountId"]); sessionAccountID != "" {
			resultAccountID = sessionAccountID
		}
		successPayload, actionErr = store.createSession(clientID, payload, client, s.api)
		resultAction = successAction(actionType, action, successPayload)
	case actionAuthenticateCliKey:
		successPayload, actionErr = store.authenticateCLIKey(clientID, payload, client, s.api)
		if actionErr == nil {
			// The CLI key is the account context for later calls.
			resultAccountID = asString(payload["cliKey"])
		}
		resultAction = successAction(actionType, action, successPayload)
	default:
		if spec.kind == actionClient {
			fn := stateOnlyActions[actionType]
			if fn == nil {
				actionErr = errors.New("internal: client action reached the API proxy")
				break
			}
			fn(store, clientID, accountID, payload, action["payload"])
			resultAction = action
			break
		}
		if _, ok := proxiedActions[actionType]; ok {
			successPayload, actionErr = store.proxiedAction(accountID, clientID, actionType, payload, client, s.api, spec)
		} else {
			successPayload, actionErr = store.proxyGraphAction(accountID, actionType, payload, client, s.api, spec)
		}
		resultAction = successAction(actionType, action, successPayload)
	}

	// CREATE_ENVIRONMENT successHandler initializes the new env's keys.
	if actionErr == nil && actionType == "envkey/api/CREATE_ENVIRONMENT" && resultAccountID != "" {
		actionErr = store.initializeEnvironment(resultAccountID, payload, client, s.api)
	}

	// handler.ts success reducers: clear revoked/outdated trusted session
	// pubkeys after every success, and process queued root replacements for
	// graph (API) actions.
	if actionErr == nil {
		targetAccountID := resultAccountID
		if targetAccountID == "" {
			targetAccountID = accountID
		}
		if targetAccountID != "" {
			if auth := store.lookupAuth(targetAccountID); auth != nil && len(asMap(auth["trustedRoot"])) > 0 {
				if _, _, _, deviceID, _ := store.authIDs(targetAccountID); deviceID != "" {
					if err := store.verifyOrgKeyable(targetAccountID, deviceID); err != nil {
						actionErr = fmt.Errorf("Updated graph broke current user's trust chain: %w", err)
					}
				}
			}
			if actionErr == nil {
				store.clearRevokedOrOutdatedSessionPubkeys(targetAccountID)
			}
			if actionErr == nil && spec.graphAction {
				// handler.ts dispatches CLEAR_ORPHANED_BLOBS after every graph
				// action, before root replacement processing.
				store.clearOrphanedBlobs(targetAccountID)
				if !spec.skipRootReplacements {
					actionErr = store.processRootPubkeyReplacements(targetAccountID, true, client, s.api)
				}
			}
			if actionErr == nil && spec.graphAction && actionType != "envkey/api/REENCRYPT_ENVS" {
				ids := store.environmentsQueuedForReencryption(targetAccountID)
				if len(ids) > 0 {
					if _, err := store.reencryptEnvs(targetAccountID, clientID,
						map[string]any{"environmentIds": toAnyStrings(ids)}, client, s.api); err != nil {
						actionErr = err
					}
				} else if actionType != actionRevokeTrustedPubkeys && actionType != actionProcessRevocationRequests &&
					store.hasPubkeyRevocationRequests(targetAccountID) {
					if _, err := store.processRevocationRequests(targetAccountID, clientID, nil, client, s.api); err != nil {
						actionErr = err
					}
				}
			}
		}
	}

	if actionErr != nil {
		// Failures otherwise vanish into the HTTP response — the browser is
		// the only place the message appears. Keep them in core.log too.
		s.cfg.Logf("action %s failed: %v", actionType, actionErr)
		response := map[string]any{
			"success": false,
			"resultAction": map[string]any{
				"type": actionType + "_FAILURE",
				"meta": map[string]any{"rootAction": map[string]any{
					"type":    actionType,
					"payload": payload,
				}},
				"payload": failurePayload(actionErr),
			},
			"diffs": []any{},
		}
		// TS server.ts:625-635 always returns finalDiffs, including failures:
		// failure producers (spinners, error maps) mutate state the UI needs.
		response["diffs"] = createPatch(
			filterActionDiffState(actionType, before),
			filterActionDiffState(actionType, store.snapshot(clientID, resultAccountID)))
		writeJSON(w, http.StatusOK, response)
		return
	}

	// Success actions also move lastActiveAt/accountLastActiveAt.
	store.touch(resultAccountID, clientID, nowMillis())
	after := store.snapshot(clientID, resultAccountID)
	diffs := createPatch(
		filterActionDiffState(actionType, before),
		filterActionDiffState(actionType, after))

	response := map[string]any{"success": true, "resultAction": resultAction}
	if returnFullState {
		response["state"] = after
	} else {
		response["diffs"] = diffs
	}

	// TS server.ts `shouldSendSocketUpdate` pushes only the non-acting-client
	// part we can reproduce: a CLI/v1 action's final diffs, so an open UI sees
	// another client's change. The acting desktop UI converges through its own
	// HTTP response — including async actions. The TS additionally sends a
	// pre-dispatch "start" patch for async app actions; Go has no separate
	// start state and must not push the final patch too, because the UI would
	// then apply the same non-idempotent patch (e.g. `/add /-`) twice.
	if shouldPushFinalDiffs(asString(client["clientName"])) {
		wsMsg = map[string]any{"type": wsTypeDiffs, "diffs": diffs}
	}
	// server.ts: queuePersistState(updatedProcState) on every successful
	// dispatch, in the background so the response is not delayed.
	s.persister.notify()
	actionSucceeded = true
	writeJSON(w, http.StatusOK, response)
}

// shouldPushFinalDiffs is the local-socket push rule for final diffs. Only
// CLI/v1 actions are pushed (server.ts shouldSendSocketUpdate's CLI branch);
// the acting app client gets its diffs from the HTTP response, so a
// COMMIT_ENVS/FETCH_ENVS issued by the UI itself is not pushed back to it.
func shouldPushFinalDiffs(clientName string) bool {
	return clientName == "cli" || clientName == "v1"
}

// filterActionDiffState mirrors server.ts getDiffs: decrypted env blobs and
// their fetch timestamps are only included for FETCH_ENVS/COMMIT_ENVS.
func filterActionDiffState(actionType string, snapshot map[string]any) map[string]any {
	if actionType == actionFetchEnvs || actionType == actionCommitEnvs {
		return snapshot
	}
	omit := map[string]bool{
		"envs": true, "changesets": true,
		"envsFetchedAt": true, "changesetsFetchedAt": true,
	}
	out := make(map[string]any, len(snapshot))
	for key, value := range snapshot {
		if !omit[key] {
			out[key] = value
		}
	}
	return out
}

func setOrDelete(m map[string]any, key string, value any) {
	if value == nil {
		delete(m, key)
		return
	}
	m[key] = value
}

func successAction(actionType string, action map[string]any, payload any) map[string]any {
	return map[string]any{
		"type": actionType + "_SUCCESS",
		"meta": map[string]any{"rootAction": map[string]any{
			"type":    actionType,
			"payload": action["payload"],
		}},
		"payload": payload,
	}
}

// backgroundStateUpdate persists state changed outside a dispatch and tells
// open UIs to refetch it (the TS background dispatch pushes socket diffs).
func (s *Server) backgroundStateUpdate() {
	s.persister.notify()
	if s.ws != nil {
		s.ws.broadcast(map[string]any{"type": "update"})
	}
}

func clientError(err error) map[string]any {
	return map[string]any{
		"type": "clientError",
		"error": map[string]any{
			"name":    "CoreProcessError",
			"message": err.Error(),
		},
	}
}

// updateEntryVal is the envUpdateAction stateProducer for UPDATE_ENTRY_VAL over
// the pending env-with-meta shape. The recorded session changes one val; the
// generic diff construction keeps reverse patches for review/reset.
func (s *stateStore) updateEntryVal(accountID string, payload map[string]any, now int64, dispatch ...any) error {
	requestClient, api := dispatchParams(dispatch)
	entryKey := asString(payload["entryKey"])
	update := payload["update"]
	if entryKey == "" {
		return errors.New("invalid UPDATE_ENTRY_VAL payload")
	}
	if target := asString(asMap(update)["inheritsEnvironmentId"]); target != "" {
		envID := asString(payload["environmentId"])
		envParentID := asString(payload["envParentId"])
		if envParentID == "" {
			if env := asMap(s.graph(accountID)[envID]); env != nil {
				envParentID = asString(env["envParentId"])
			}
		}
		if s.pendingInheritingEnvironmentIDs(accountID, envParentID, envID, entryKey)[target] {
			return nil
		}
	}
	return s.envUpdate(accountID, actionUpdateEntryVal, payload, now, requestClient, api, func(env map[string]any) {
		asMap(env["variables"])[entryKey] = update
	})
}

// pendingInheritingEnvironmentIDs mirrors getPendingInheritingEnvironmentIds:
// siblings whose pending inheritance chain for key includes envID.
func (s *stateStore) pendingInheritingEnvironmentIDs(accountID, envParentID, envID, key string) map[string]bool {
	out := map[string]bool{}
	updates := s.pendingEnvUpdates(accountID)
	for _, raw := range s.graph(accountID) {
		env := asMap(raw)
		if env == nil || asString(env["type"]) != "environment" ||
			asString(env["envParentId"]) != envParentID || asString(env["id"]) == envID {
			continue
		}
		for _, inheritedID := range s.inheritanceChain(updates, accountID, asString(env["id"]), key) {
			if inheritedID == envID {
				out[asString(env["id"])] = true
				break
			}
		}
	}
	return out
}

// dispatchParams accepts the optional (requestClient, api) pair threaded from
// the action dispatcher. Tests call the action helpers without it.
func dispatchParams(dispatch []any) (any, apiPoster) {
	var client any
	var api apiPoster
	if len(dispatch) > 0 {
		client = dispatch[0]
	}
	if len(dispatch) > 1 {
		api, _ = dispatch[1].(apiPoster)
	}
	return client, api
}

func (s *stateStore) initializeEnvironment(accountID string, payload map[string]any, client any, api apiPoster) error {
	envParentID := asString(payload["envParentId"])
	environmentRoleID := asString(payload["environmentRoleId"])
	var newest map[string]any
	for _, raw := range s.graph(accountID) {
		env := asMap(raw)
		if env == nil || asString(env["type"]) != "environment" {
			continue
		}
		if envParentID != "" && asString(env["envParentId"]) != envParentID {
			continue
		}
		if environmentRoleID != "" && asString(env["environmentRoleId"]) != environmentRoleID {
			continue
		}
		if s.envEntry(accountID, envComposite(asString(env["id"]), "env")) != nil {
			continue
		}
		createdAt, _ := numberInt(env["createdAt"])
		newestAt, _ := numberInt(newest["createdAt"])
		if newest == nil || createdAt > newestAt {
			newest = env
		}
	}
	if newest == nil {
		return nil
	}
	return s.commitEnvs(accountID, map[string]any{
		"pendingEnvironmentIds": []any{asString(newest["id"])},
		"initEnvs":              true,
	}, client, api)
}

// envUpdate is the envUpdateAction pipeline (lib/envs/updates.ts:26): apply
// updateFn to the pending env's variables, recompute inherits, diff, drop
// overwritten pending edits, re-diff, and queue {diffs, reverse}. Shared by
// UPDATE_ENTRY_VAL and CREATE/UPDATE/REMOVE_ENTRY (handlers/envs.ts:60-83).
func (s *stateStore) envUpdate(accountID, actionType string, payload map[string]any, now int64, requestClient any, api apiPoster, update func(env map[string]any)) error {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return errors.New("account state missing")
	}
	envID := asString(payload["environmentId"])
	envParentID := asString(payload["envParentId"])
	if envID == "" {
		return errors.New("invalid " + actionType + " payload")
	}
	if envParentID == "" {
		if env := asMap(s.graph(accountID)[envID]); env != nil {
			envParentID = asString(env["envParentId"])
		}
	}

	// A keys-only fetch leaves {key, env:{}}; diffs built against that would be
	// "add" where TS (with the env fetched) produces "replace". Backfill first.
	if api != nil {
		if env := asMap(s.graph(accountID)[envID]); env != nil && asString(env["type"]) == "environment" {
			entry := s.envEntry(accountID, envComposite(envID, "env"))
			if entry == nil || (asString(entry["key"]) != "" && len(asMap(entry["env"])) == 0) {
				if _, err := s.fetchEnvs(accountID, map[string]any{
					"byEnvParentId": map[string]any{envParentID: map[string]any{"envs": true}},
					"forceFull":     true,
				}, requestClient, api); err != nil {
					return err
				}
			}
		}
	}

	base, err := s.pendingEnvWithMeta(accountID, envID)
	if err != nil {
		return err
	}
	updated, err := deepCopyJSON(base)
	if err != nil {
		return err
	}
	updatedMap := asMap(updated)
	if asMap(updatedMap["variables"]) == nil {
		updatedMap["variables"] = map[string]any{}
	}
	update(updatedMap)
	updatedMap["inherits"] = inheritsForVariables(asMap(updatedMap["variables"]))

	diffs := createPatch(base, updatedMap)
	if len(diffs) == 0 {
		return nil
	}
	entryKeys := map[string]bool{}
	for _, op := range diffs {
		path, _ := op["path"].(string)
		if idx := strings.Index(path, "variables/"); idx >= 0 {
			rest := path[idx+len("variables/"):]
			key := strings.SplitN(rest, "/", 2)[0]
			if key != "" {
				entryKeys[key] = true
			}
		}
	}

	// clearOverwrittenActionsProducer: an earlier pending edit for one of the
	// same keys is replaced by this one (then the diff is recomputed).
	updates := s.pendingEnvUpdates(accountID)
	kept := make([]any, 0, len(updates))
	for _, raw := range updates {
		meta := asMap(asMap(raw)["meta"])
		if asString(meta["environmentId"]) != envID {
			kept = append(kept, raw)
			continue
		}
		overwrite := false
		for _, rawKey := range asSlice(meta["entryKeys"]) {
			if entryKeys[asString(rawKey)] {
				overwrite = true
				break
			}
		}
		if !overwrite {
			kept = append(kept, raw)
		}
	}
	if len(kept) != len(updates) {
		base, err = s.pendingEnvWithMetaFrom(kept, accountID, envID)
		if err != nil {
			return err
		}
		cloned, err := deepCopyJSON(base)
		if err != nil {
			return err
		}
		updatedMap, _ = cloned.(map[string]any)
		if asMap(updatedMap["variables"]) == nil {
			updatedMap["variables"] = map[string]any{}
		}
		update(updatedMap)
		updatedMap["inherits"] = inheritsForVariables(asMap(updatedMap["variables"]))
		diffs = createPatch(base, updatedMap)
	}

	reverse := createPatch(updatedMap, base)
	keys := make([]any, 0, len(entryKeys))
	for _, op := range diffs {
		path, _ := op["path"].(string)
		if idx := strings.Index(path, "variables/"); idx >= 0 {
			rest := path[idx+len("variables/"):]
			key := strings.SplitN(rest, "/", 2)[0]
			if key != "" && !containsString(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	pending := map[string]any{
		"type": actionType,
		"payload": map[string]any{
			"diffs":   toAnySlice(diffs),
			"reverse": toAnySlice(reverse),
		},
		"meta": map[string]any{
			"envParentId":   envParentID,
			"environmentId": envID,
			"entryKeys":     keys,
			"pendingAt":     now,
		},
	}
	if actionType == actionRevertEnvironment {
		// envUpdateAction carries the target version on revert payloads
		// (updates.ts:105-116); undefined for every other action is dropped.
		asMap(pending["payload"])["revert"] = payload["version"]
	}
	acct["pendingEnvUpdates"] = append(kept, pending)
	acct["pendingEnvsUpdatedAt"] = now
	return nil
}

func containsString(list []any, value string) bool {
	for _, item := range list {
		if asString(item) == value {
			return true
		}
	}
	return false
}

func toAnySlice[T any](in []T) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// pendingEnvWithMeta is getPendingEnvWithMeta: base env from state.envs plus
// pending UPDATE_ENTRY_VAL patches applied.
func (s *stateStore) pendingEnvWithMeta(accountID, envID string) (map[string]any, error) {
	return s.pendingEnvWithMetaFrom(s.pendingEnvUpdates(accountID), accountID, envID)
}

func (s *stateStore) pendingEnvWithMetaFrom(updates []any, accountID, envID string) (map[string]any, error) {
	base, err := s.envBase(accountID, envID)
	if err != nil {
		return nil, err
	}
	return applyPendingToEnv(base, pendingForEnvironment(updates, envID))
}

// envBase is the committed env with meta: {variables, inherits} from state.envs
// (TS getEnvWithMeta), without pending updates applied.
func (s *stateStore) envBase(accountID, envID string) (map[string]any, error) {
	entry := s.envEntry(accountID, envComposite(envID, "env"))
	variables := map[string]any{}
	if entry != nil {
		raw, err := deepCopyJSON(entry["env"])
		if err != nil {
			return nil, err
		}
		if m, ok := raw.(map[string]any); ok {
			variables = m
		}
	}
	inherits := inheritsForVariables(variables)
	if meta := s.envEntry(accountID, envComposite(envID, "meta")); meta != nil {
		metaEnv := asMap(meta["env"])
		for key, rawCell := range asMap(metaEnv["variables"]) {
			cell := asMap(variables[key])
			if cell == nil {
				cell = map[string]any{}
				variables[key] = cell
			}
			for field, value := range asMap(rawCell) {
				cell[field] = value
			}
		}
		if metaInherits := asMap(metaEnv["inherits"]); metaInherits != nil {
			inherits = metaInherits
		}
	}
	if inheritsEntry := s.envEntry(accountID, envComposite(envID, "inherits")); inheritsEntry != nil {
		if fromComposite := asMap(asMap(inheritsEntry["env"])["inherits"]); fromComposite != nil {
			inherits = fromComposite
		}
	}
	return map[string]any{
		"variables": variables,
		"inherits":  inherits,
	}, nil
}

func inheritsForVariables(variables map[string]any) map[string]any {
	inherits := map[string]any{}
	for key, raw := range variables {
		entry := asMap(raw)
		if entry == nil {
			continue
		}
		id := asString(entry["inheritsEnvironmentId"])
		if id == "" {
			continue
		}
		list, _ := inherits[id].([]any)
		inherits[id] = append(list, key)
	}
	return inherits
}

// refreshSession mirrors handlers/sessions.ts REFRESH_SESSION: GET_SESSION,
// update auth/graph, verify the trusted root/current device, and return the
// API timestamp.
func (s *stateStore) refreshSession(accountID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	s.ensureAccount(accountID)
	apiPayload := map[string]any{}
	if omit, _ := payload["omitGraphUpdatedAt"].(bool); !omit {
		if gu := s.graphUpdatedAt(accountID); gu != nil {
			apiPayload["graphUpdatedAt"] = gu
		}
	}
	res, err := postAPI(api, s, accountID, "envkey/api/GET_SESSION", apiPayload,
		client, []string{"fetchMetaAction"}, nil, nil)
	if err != nil {
		return nil, err
	}
	if asString(res["type"]) == "notModified" {
		if acct := s.accountStates[accountID]; acct != nil {
			acct["fetchSessionNotModified"] = true
		}
		return map[string]any{"notModified": true}, nil
	}
	graph := asMap(res["graph"])
	if graph == nil {
		return nil, errors.New("GET_SESSION response has no graph")
	}
	acct := s.accountStates[accountID]
	auth := s.lookupAuth(accountID)
	if acct == nil || auth == nil {
		return nil, errors.New("account state missing")
	}

	for _, key := range []string{"token", "email", "firstName", "lastName", "uid", "provider", "userId", "deviceId"} {
		if value, ok := res[key]; ok {
			auth[key] = value
		}
	}
	timestamp := res["timestamp"]
	auth["lastAuthAt"] = timestamp
	orgID := asString(res["orgId"])
	org := asMap(graph[orgID])
	if org != nil {
		auth["orgName"] = org["name"]
		if settings := asMap(org["settings"]); settings != nil {
			if crypto := asMap(settings["crypto"]); crypto != nil {
				for _, key := range []string{"requiresPassphrase", "requiresLockout", "lockoutMs"} {
					if value, ok := crypto[key]; ok {
						auth[key] = value
					} else {
						delete(auth, key)
					}
				}
			}
		}
	}
	acct["signedTrustedRoot"] = res["signedTrustedRoot"]
	acct["graph"] = graph
	acct["graphUpdatedAt"] = res["graphUpdatedAt"]
	acct["fetchSessionNotModified"] = false
	delete(acct, "fetchSessionError")

	if err := s.verifySignedTrustedRoot(accountID); err != nil {
		return nil, err
	}
	_, _, _, deviceID, _ := s.authIDs(accountID)
	if deviceID != "" {
		if err := s.verifyOrgKeyable(accountID, deviceID); err != nil {
			return nil, err
		}
	}
	if err := s.syncSessionEnvs(accountID, client, api); err != nil {
		return nil, err
	}
	if err := s.initSessionEnvironments(accountID, client, api); err != nil {
		return nil, err
	}
	if err := s.upgradeSessionCrypto(accountID, client, api); err != nil {
		return nil, err
	}
	return map[string]any{"timestamp": timestamp}, nil
}

// refreshAccountSession is the REFRESH_SESSION state effect shared by the
// action and org-socket paths. It touches the account and clears blobs the
// refreshed graph no longer references. The caller holds store.mu and handles
// persistence and local-socket notification.
func (s *stateStore) refreshAccountSession(accountID, clientID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	s.touch(accountID, clientID, nowMillis())
	res, err := s.refreshSession(accountID, payload, client, api)
	if err != nil {
		return nil, err
	}
	if notModified, _ := res["notModified"].(bool); !notModified {
		s.clearOrphanedBlobs(accountID)
	}
	return res, nil
}

// upgradeSessionCrypto mirrors upgradeCryptoIfNeeded: when the org has not
// been upgraded to the 2.1 crypto envelope, re-commit every writable
// environment with upgradeCrypto=true.
func (s *stateStore) upgradeSessionCrypto(accountID string, client any, api apiPoster) error {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return err
	}
	rawGraph := s.graph(accountID)
	var org map[string]any
	for _, raw := range rawGraph {
		obj := asMap(raw)
		if obj != nil && asString(obj["type"]) == "org" {
			org = obj
			break
		}
	}
	if org == nil || truthy(org["upgradedCrypto-2.1.0"]) {
		return nil
	}
	_, currentUserID, _, _, _ := s.authIDs(accountID)
	var envIDs []string
	parents := map[string]bool{}
	for _, env := range graph.Environments() {
		rawEnv := asMap(rawGraph[env.ID])
		if rawEnv == nil || truthy(rawEnv["upgradedCrypto-2.1.0"]) ||
			!graph.CanUpdateEnv(currentUserID, env.ID) {
			continue
		}
		envIDs = append(envIDs, env.ID)
		parents[env.EnvParentID] = true
	}
	if len(envIDs) == 0 {
		return nil
	}
	if err := s.ensureEnvParentsFetched(accountID, parents, nil, false, client, api); err != nil {
		return err
	}
	ids := make([]any, len(envIDs))
	for i, id := range envIDs {
		ids[i] = id
	}
	return s.commitEnvs(accountID, map[string]any{
		"pendingEnvironmentIds": ids,
		"upgradeCrypto":         true,
	}, client, api)
}

// initSessionEnvironments mirrors initEnvironmentsIfNeeded: initialize locals
// and environments the current user can update but that have no key yet.
func (s *stateStore) initSessionEnvironments(accountID string, client any, api apiPoster) error {
	graph, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return err
	}
	_, currentUserID, _, _, _ := s.authIDs(accountID)
	if currentUserID == "" {
		return nil
	}
	rawGraph := s.graph(accountID)
	users := append(graph.OrgUsers(), graph.CliUsers()...)
	var parentIDs []string
	for id, raw := range rawGraph {
		if kind := asString(asMap(raw)["type"]); kind == "app" || kind == "block" {
			parentIDs = append(parentIDs, id)
		}
	}
	var ids []any
	for _, parentID := range parentIDs {
		parent := asMap(rawGraph[parentID])
		localsUpdated := asMap(parent["localsUpdatedAtByUserId"])
		requireReinit := truthy(parent["localsRequireReinit"])
		for _, user := range users {
			if user.DeactivatedAt != 0 || user.DeletedAt != 0 {
				continue
			}
			updated, _ := numberInt(localsUpdated[user.ID])
			if (updated != 0 && !requireReinit) ||
				!graph.CanReadLocals(user.ID, parentID, user.ID) ||
				!graph.CanUpdateLocals(currentUserID, parentID, user.ID) {
				continue
			}
			ids = append(ids, parentID+"|"+user.ID)
		}
	}
	for _, env := range graph.Environments() {
		if graph.CanUpdateEnv(currentUserID, env.ID) &&
			(env.EnvUpdatedAt == 0 || truthy(asMap(rawGraph[env.ID])["requiresReinit"])) {
			ids = append(ids, env.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return s.commitEnvs(accountID, map[string]any{
		"pendingEnvironmentIds": ids,
		"initEnvs":              true,
	}, client, api)
}

// syncSessionEnvs mirrors sessions.ts: refetch loaded and pending environment
// parents after a session refresh/create.
func (s *stateStore) syncSessionEnvs(accountID string, client any, api apiPoster) error {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	parents := map[string]bool{}
	for id := range asMap(acct["envsFetchedAt"]) {
		parents[id] = true
	}
	for _, raw := range asSlice(acct["pendingEnvUpdates"]) {
		if parentID := asString(asMap(asMap(raw)["meta"])["envParentId"]); parentID != "" {
			parents[parentID] = true
		}
	}
	if len(parents) == 0 {
		return nil
	}
	byParent := map[string]any{}
	for id := range parents {
		byParent[id] = map[string]any{"envs": true}
	}
	_, err := s.fetchEnvs(accountID, map[string]any{"byEnvParentId": byParent}, client, api)
	return err
}
