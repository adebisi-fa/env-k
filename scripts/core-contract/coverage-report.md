# Core contract inventory

Generated from 61 TS and 62 Go files.

| Action | Source | Status | Reason |
| --- | --- | --- | --- |
| `envkey/api/ACCEPT_DEVICE_GRANT` | ts | implemented |  |
| `envkey/api/ACCEPT_INVITE` | ts | implemented |  |
| `envkey/api/AUTHENTICATE_CLI_KEY` | ts | implemented |  |
| `envkey/api/BULK_GRAPH_ACTION` | ts | implemented |  |
| `envkey/api/CHECK_EMAIL_TOKEN_VALID` | ts | implemented |  |
| `envkey/api/CHECK_ENVKEY` | ts | excluded | server /fetch route, not a core dispatch action |
| `envkey/api/CHECK_SCIM_PROVIDER` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/api/CLEAR_ORG_TOKENS` | ts | excluded | internal token cleanup, not a public core action |
| `envkey/api/CLEAR_TOKEN` | ts | implemented |  |
| `envkey/api/CLEAR_USER_TOKENS` | ts | excluded | internal token cleanup, not a public core action |
| `envkey/api/CLOUD_BILLING_CANCEL_SUBSCRIPTION` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_CHECK_PROMOTION_CODE` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_CHECK_V1_PENDING_UPGRADE` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_FETCH_INVOICES` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_INVOICE_CREATED` | ts | excluded | cloud billing/webhook surface; not part of the local core |
| `envkey/api/CLOUD_BILLING_LOAD_PRODUCTS` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_PAYMENT_FAILED` | ts | excluded | cloud billing/webhook surface; not part of the local core |
| `envkey/api/CLOUD_BILLING_PAYMENT_SUCCEEDED` | ts | excluded | cloud billing/webhook surface; not part of the local core |
| `envkey/api/CLOUD_BILLING_SUBSCRIBE_PRODUCT` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_UPDATE_PAYMENT_METHOD` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_UPDATE_SETTINGS` | ts | implemented |  |
| `envkey/api/CLOUD_BILLING_UPDATE_SUBSCRIPTION` | ts | excluded | cloud billing/webhook surface; not part of the local core |
| `envkey/api/CLOUD_BILLING_UPDATE_SUBSCRIPTION_QUANTITY` | ts | implemented |  |
| `envkey/api/CONNECT_BLOCK` | ts | implemented |  |
| `envkey/api/CREATE_APP` | ts | implemented |  |
| `envkey/api/CREATE_APP_BLOCK_GROUP` | ts | implemented |  |
| `envkey/api/CREATE_APP_GROUP_BLOCK` | ts | implemented |  |
| `envkey/api/CREATE_APP_GROUP_BLOCK_GROUP` | ts | implemented |  |
| `envkey/api/CREATE_APP_GROUP_USER` | ts | implemented |  |
| `envkey/api/CREATE_APP_GROUP_USER_GROUP` | ts | implemented |  |
| `envkey/api/CREATE_APP_USER_GROUP` | ts | implemented |  |
| `envkey/api/CREATE_BLOCK` | ts | implemented |  |
| `envkey/api/CREATE_CLI_USER` | ts | implemented |  |
| `envkey/api/CREATE_DEVICE_GRANT` | ts | implemented |  |
| `envkey/api/CREATE_EMAIL_VERIFICATION` | ts | implemented |  |
| `envkey/api/CREATE_ENVIRONMENT` | ts | implemented |  |
| `envkey/api/CREATE_EXTERNAL_AUTH_INVITE_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/api/CREATE_EXTERNAL_AUTH_SESSION` | ts | implemented |  |
| `envkey/api/CREATE_GROUP` | ts | implemented |  |
| `envkey/api/CREATE_GROUP_MEMBERSHIP` | ts | implemented |  |
| `envkey/api/CREATE_INVITE` | ts | implemented |  |
| `envkey/api/CREATE_LOCAL_KEY` | ts | implemented |  |
| `envkey/api/CREATE_ORG_SAML_PROVIDER` | ts | implemented |  |
| `envkey/api/CREATE_RECOVERY_KEY` | ts | implemented |  |
| `envkey/api/CREATE_SCIM_PROVISIONING_PROVIDER` | ts | implemented |  |
| `envkey/api/CREATE_SCIM_USER` | ts | excluded | SCIM provisioning is enterprise/cloud surface, not in this core |
| `envkey/api/CREATE_SERVER` | ts | implemented |  |
| `envkey/api/CREATE_SESSION` | ts | implemented |  |
| `envkey/api/CREATE_VARIABLE_GROUP` | ts | excluded | variable groups are not used by this fork core |
| `envkey/api/DELETE_APP` | ts | implemented |  |
| `envkey/api/DELETE_APP_BLOCK_GROUP` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/DELETE_APP_GROUP_BLOCK` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/DELETE_APP_GROUP_BLOCK_GROUP` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/DELETE_APP_GROUP_USER` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/DELETE_APP_GROUP_USER_GROUP` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/DELETE_APP_USER_GROUP` | ts | implemented |  |
| `envkey/api/DELETE_BLOCK` | ts | implemented |  |
| `envkey/api/DELETE_CLI_USER` | ts | implemented |  |
| `envkey/api/DELETE_ENVIRONMENT` | ts | implemented |  |
| `envkey/api/DELETE_EXTERNAL_AUTH_PROVIDER` | ts | implemented |  |
| `envkey/api/DELETE_GROUP` | ts | implemented |  |
| `envkey/api/DELETE_GROUP_MEMBERSHIP` | ts | implemented |  |
| `envkey/api/DELETE_INCLUDED_APP_ROLE` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/api/DELETE_LOCAL_KEY` | ts | implemented |  |
| `envkey/api/DELETE_ORG` | ts | implemented |  |
| `envkey/api/DELETE_SCIM_PROVISIONING_PROVIDER` | ts | excluded | SCIM provisioning is enterprise/cloud surface, not in this core |
| `envkey/api/DELETE_SCIM_USER` | ts | excluded | SCIM provisioning is enterprise/cloud surface, not in this core |
| `envkey/api/DELETE_SERVER` | ts | implemented |  |
| `envkey/api/DELETE_VARIABLE_GROUP` | ts | excluded | variable groups are not used by this fork core |
| `envkey/api/DISCONNECT_BLOCK` | ts | implemented |  |
| `envkey/api/ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY` | ts | excluded | server /fetch route, not a core dispatch action |
| `envkey/api/FETCH_DELETED_GRAPH` | ts | excluded | UI-only recovery read, not dispatched by this core |
| `envkey/api/FETCH_ENVKEY` | ts | excluded | server /fetch route, not a core dispatch action |
| `envkey/api/FETCH_ENVS` | ts | implemented |  |
| `envkey/api/FETCH_LOGS` | ts | implemented |  |
| `envkey/api/FETCH_ORG_STATS` | ts | implemented |  |
| `envkey/api/FINISHED_ORG_IMPORT` | ts | implemented |  |
| `envkey/api/FORGET_DEVICE` | ts | implemented |  |
| `envkey/api/GENERATE_KEY` | ts | implemented |  |
| `envkey/api/GET_EXTERNAL_AUTH_ORGS` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/api/GET_EXTERNAL_AUTH_PROVIDERS` | ts | implemented |  |
| `envkey/api/GET_EXTERNAL_AUTH_SESSION` | ts | implemented |  |
| `envkey/api/GET_EXTERNAL_AUTH_USERS` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/api/GET_SCIM_USER` | ts | excluded | SCIM provisioning is enterprise/cloud surface, not in this core |
| `envkey/api/GET_SESSION` | ts | implemented |  |
| `envkey/api/GRANT_APP_ACCESS` | ts | implemented |  |
| `envkey/api/INIT_SELF_HOSTED` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/api/INTEGRATIONS_VANTA_CREATE_EXTERNAL_AUTH_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/api/INTEGRATIONS_VANTA_GET_EXTERNAL_AUTH_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/api/INTEGRATIONS_VANTA_OAUTH_CALLBACK` | ts | excluded | Vanta integration is enterprise/cloud only |
| `envkey/api/INTEGRATIONS_VANTA_REMOVE_CONNECTION` | ts | excluded | Vanta integration is enterprise/cloud only |
| `envkey/api/LIST_INVITABLE_SCIM_USERS` | ts | implemented |  |
| `envkey/api/LIST_SCIM_USERS` | ts | excluded | SCIM provisioning is enterprise/cloud surface, not in this core |
| `envkey/api/LOAD_DEVICE_GRANT` | ts | implemented |  |
| `envkey/api/LOAD_INVITE` | ts | implemented |  |
| `envkey/api/LOAD_RECOVERY_KEY` | ts | implemented |  |
| `envkey/api/OAUTH_CALLBACK` | ts | excluded | OAuth callback is server/UI surface |
| `envkey/api/RBAC_CREATE_APP_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/RBAC_CREATE_ENVIRONMENT_ROLE` | ts | implemented |  |
| `envkey/api/RBAC_CREATE_INCLUDED_APP_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/RBAC_CREATE_ORG_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/RBAC_DELETE_APP_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/RBAC_DELETE_ENVIRONMENT_ROLE` | ts | implemented |  |
| `envkey/api/RBAC_DELETE_ORG_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/RBAC_REORDER_ENVIRONMENT_ROLES` | ts | implemented |  |
| `envkey/api/RBAC_UPDATE_APP_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE` | ts | implemented |  |
| `envkey/api/RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS` | ts | implemented |  |
| `envkey/api/RBAC_UPDATE_ORG_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/api/REDEEM_RECOVERY_KEY` | ts | implemented |  |
| `envkey/api/REENCRYPT_ENVS` | ts | implemented |  |
| `envkey/api/REGISTER` | ts | implemented |  |
| `envkey/api/REMOVE_APP_ACCESS` | ts | implemented |  |
| `envkey/api/REMOVE_FROM_ORG` | ts | implemented |  |
| `envkey/api/RENAME_APP` | ts | implemented |  |
| `envkey/api/RENAME_BLOCK` | ts | implemented |  |
| `envkey/api/RENAME_CLI_USER` | ts | implemented |  |
| `envkey/api/RENAME_GROUP` | ts | implemented |  |
| `envkey/api/RENAME_ORG` | ts | implemented |  |
| `envkey/api/RENAME_USER` | ts | implemented |  |
| `envkey/api/REORDER_APP_BLOCK_GROUPS` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/REORDER_APP_GROUP_BLOCKS` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/REORDER_APP_GROUP_BLOCK_GROUPS` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/REORDER_BLOCKS` | ts | implemented |  |
| `envkey/api/REORDER_GROUP_MEMBERSHIPS` | ts | excluded | group membership/reorder actions are dispatched by the server/UI direct surface |
| `envkey/api/REVOKE_DEVICE` | ts | implemented |  |
| `envkey/api/REVOKE_DEVICE_GRANT` | ts | implemented |  |
| `envkey/api/REVOKE_INVITE` | ts | implemented |  |
| `envkey/api/REVOKE_KEY` | ts | implemented |  |
| `envkey/api/REVOKE_TRUSTED_PUBKEYS` | ts | implemented | not dispatched by this core; classified for the contract inventory |
| `envkey/api/SAML_ACS_CALLBACK` | ts | excluded | SAML/SSO surface is enterprise/cloud only |
| `envkey/api/SELF_HOSTED_RESYNC_FAILOVER` | ts | implemented |  |
| `envkey/api/SET_APP_ALLOWED_IPS` | ts | implemented |  |
| `envkey/api/SET_ORG_ALLOWED_IPS` | ts | implemented |  |
| `envkey/api/STARTED_ORG_IMPORT` | ts | implemented |  |
| `envkey/api/UNSUBSCRIBE_CLOUD_LIFECYCLE_EMAILS` | ts | excluded | cloud email lifecycle surface |
| `envkey/api/UPDATE_APP_SETTINGS` | ts | implemented |  |
| `envkey/api/UPDATE_BLOCK_SETTINGS` | ts | implemented |  |
| `envkey/api/UPDATE_ENVIRONMENT_SETTINGS` | ts | implemented |  |
| `envkey/api/UPDATE_ENVS` | ts | implemented |  |
| `envkey/api/UPDATE_LICENSE` | ts | implemented |  |
| `envkey/api/UPDATE_ORG_SAML_SETTINGS` | ts | implemented |  |
| `envkey/api/UPDATE_ORG_SETTINGS` | ts | implemented |  |
| `envkey/api/UPDATE_SCIM_PROVISIONING_PROVIDER` | ts | implemented |  |
| `envkey/api/UPDATE_SCIM_USER` | ts | excluded | SCIM provisioning is enterprise/cloud surface, not in this core |
| `envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY` | ts | implemented |  |
| `envkey/api/UPDATE_USER_ROLE` | ts | implemented |  |
| `envkey/api/UPGRADE_SELF_HOSTED` | ts | implemented |  |
| `envkey/api/UPGRADE_SELF_HOSTED_FORCE_CLEAR` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/client/ACCEPT_DEVICE_GRANT` | ts | implemented |  |
| `envkey/client/ACCEPT_INVITE` | ts | implemented |  |
| `envkey/client/ACCOUNT_ACTIVE` | ts | excluded | internal UI activity marker |
| `envkey/client/ADD_PENDING_INVITE` | ts | implemented |  |
| `envkey/client/ADD_TRUSTED_SESSION_PUBKEY` | ts | excluded | internal trust reducer |
| `envkey/client/APPROVE_DEVICES` | ts | implemented |  |
| `envkey/client/AUTHENTICATE_CLI_KEY` | ts | implemented |  |
| `envkey/client/CHECK_SELF_HOSTED_UPGRADES_AVAILABLE` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/client/CLEAR_ALL_GENERATED_ENVKEYS` | ts | implemented |  |
| `envkey/client/CLEAR_CACHED` | ts | excluded | internal UI cache action |
| `envkey/client/CLEAR_DEVICE_LOCKOUT` | ts | implemented |  |
| `envkey/client/CLEAR_DEVICE_PASSPHRASE` | ts | implemented |  |
| `envkey/client/CLEAR_GENERATED_CLI_USERS` | ts | implemented |  |
| `envkey/client/CLEAR_GENERATED_DEVICE_GRANTS` | ts | implemented |  |
| `envkey/client/CLEAR_GENERATED_ENVKEY` | ts | implemented |  |
| `envkey/client/CLEAR_GENERATED_INVITES` | ts | implemented |  |
| `envkey/client/CLEAR_GENERATED_RECOVERY_KEY` | ts | implemented |  |
| `envkey/client/CLEAR_LOGS` | ts | implemented |  |
| `envkey/client/CLEAR_ORPHANED_BLOBS` | ts | implemented |  |
| `envkey/client/CLEAR_PENDING_EXTERNAL_AUTH_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/CLEAR_PENDING_SELF_HOSTED_DEPLOYMENT` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/client/CLEAR_THROTTLE_ERROR` | ts | implemented |  |
| `envkey/client/CLEAR_TRUSTED_SESSION_PUBKEY` | ts | excluded | internal trust reducer |
| `envkey/client/COMMIT_ENVS` | ts | implemented |  |
| `envkey/client/CONNECT_BLOCKS` | ts | implemented |  |
| `envkey/client/CREATE_APP` | ts | implemented |  |
| `envkey/client/CREATE_BLOCK` | ts | implemented |  |
| `envkey/client/CREATE_CLI_USER` | ts | implemented |  |
| `envkey/client/CREATE_ENTRY` | ts | implemented |  |
| `envkey/client/CREATE_ENTRY_ROW` | ts | implemented |  |
| `envkey/client/CREATE_EXTERNAL_AUTH_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_INVITE` | ts | implemented |  |
| `envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN` | ts | implemented |  |
| `envkey/client/CREATE_GROUP_MEMBERSHIPS` | ts | implemented |  |
| `envkey/client/CREATE_LOCAL_KEY` | ts | implemented |  |
| `envkey/client/CREATE_RECOVERY_KEY` | ts | implemented |  |
| `envkey/client/CREATE_SERVER` | ts | implemented |  |
| `envkey/client/CREATE_SESSION` | ts | implemented |  |
| `envkey/client/CRYPTO_STATUS_INCREMENT` | ts | excluded | internal crypto progress reducer |
| `envkey/client/DECRYPT_ORG_ARCHIVE` | ts | implemented |  |
| `envkey/client/DEPLOY_SELF_HOSTED` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/client/DISCONNECT_CLIENT` | ts | implemented |  |
| `envkey/client/EDIT_PENDING_INVITE` | ts | implemented |  |
| `envkey/client/EXPORT_ENVIRONMENT` | ts | implemented |  |
| `envkey/client/EXPORT_ORG` | ts | implemented |  |
| `envkey/client/FETCHED_CLIENT_STATE` | ts | excluded | /state is the public read surface |
| `envkey/client/FETCH_ENVS` | ts | implemented |  |
| `envkey/client/FORGET_DEVICE` | ts | implemented |  |
| `envkey/client/GENERATE_KEY` | ts | implemented |  |
| `envkey/client/GET_SESSION` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/GRANT_APPS_ACCESS` | ts | implemented |  |
| `envkey/client/IMPORT_ENVIRONMENT` | ts | implemented |  |
| `envkey/client/IMPORT_ORG` | ts | implemented |  |
| `envkey/client/INCLUDE_APP_ROLES` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/INIT_DEVICE` | ts | implemented |  |
| `envkey/client/INTEGRATIONS_VANTA_CLEAR_PENDING_EXTERNAL_AUTH_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/INTEGRATIONS_VANTA_CREATE_EXTERNAL_AUTH_SESSION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/INTEGRATIONS_VANTA_CREATE_EXTERNAL_AUTH_SESSION_FOR_CONNECTION` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/INTEGRATIONS_VANTA_RESET_EXTERNAL_AUTH` | ts | implemented |  |
| `envkey/client/INTEGRATIONS_VANTA_SET_EXTERNAL_AUTH_SESSION_RESULT` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/INTEGRATIONS_VANTA_WAIT_FOR_EXTERNAL_AUTH` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/INVITE_USERS` | ts | implemented |  |
| `envkey/client/LOAD_DEVICE_GRANT` | ts | implemented |  |
| `envkey/client/LOAD_INVITE` | ts | implemented |  |
| `envkey/client/LOAD_RECOVERY_KEY` | ts | implemented |  |
| `envkey/client/LOAD_V1_UPGRADE` | ts | excluded | legacy v1 migration client is intentionally unported |
| `envkey/client/LOAD_V1_UPGRADE_INVITE` | ts | excluded | legacy v1 migration client is intentionally unported |
| `envkey/client/LOCK_DEVICE` | ts | implemented |  |
| `envkey/client/MERGE_PERSISTED` | ts | excluded | internal startup reducer |
| `envkey/client/NETWORK_REACHABLE` | ts | excluded | internal network status reducer |
| `envkey/client/NETWORK_UNREACHABLE` | ts | excluded | internal network status reducer |
| `envkey/client/OPEN_URL` | ts | implemented |  |
| `envkey/client/PROCESS_REVOCATION_REQUESTS` | ts | implemented | internal trust reducer, covered through graph actions |
| `envkey/client/PROCESS_ROOT_PUBKEY_REPLACEMENTS` | ts | excluded | internal trust reducer, covered through graph actions |
| `envkey/client/QUEUE_REFRESH_SESSION` | ts | excluded | internal UI scheduler action |
| `envkey/client/RBAC_CREATE_ENVIRONMENT_ROLE` | ts | implemented |  |
| `envkey/client/RBAC_UPDATE_APP_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/client/RBAC_UPDATE_ENVIRONMENT_ROLE` | ts | implemented |  |
| `envkey/client/RBAC_UPDATE_ORG_ROLE` | ts | excluded | RBAC role mutations are dispatched by the server/UI direct surface |
| `envkey/client/RECEIVED_ORG_SOCKET_MESSAGE` | ts | excluded | org socket handler, not a dispatched action |
| `envkey/client/REDEEM_RECOVERY_KEY` | ts | implemented |  |
| `envkey/client/REENCRYPT_ENVS` | ts | implemented |  |
| `envkey/client/REENCRYPT_PERMITTED_LOOP` | ts | excluded | internal UI loop, not a public action |
| `envkey/client/REFRESH_SESSION` | ts | implemented |  |
| `envkey/client/REGISTER` | ts | implemented |  |
| `envkey/client/REMOVE_ENTRY` | ts | implemented |  |
| `envkey/client/REMOVE_ENTRY_ROW` | ts | implemented |  |
| `envkey/client/REMOVE_PENDING_INVITE` | ts | implemented |  |
| `envkey/client/RESET_CLIENT_STATE` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/RESET_DEVICE_GRANT` | ts | implemented |  |
| `envkey/client/RESET_EMAIL_VERIFICATION` | ts | implemented |  |
| `envkey/client/RESET_ENVS` | ts | implemented |  |
| `envkey/client/RESET_EXTERNAL_AUTH` | ts | implemented |  |
| `envkey/client/RESET_INVITE` | ts | implemented |  |
| `envkey/client/RESET_ORG_IMPORT` | ts | implemented |  |
| `envkey/client/RESET_RECOVERY_KEY` | ts | implemented |  |
| `envkey/client/RESET_V1_UPGRADE` | ts | implemented |  |
| `envkey/client/REVERT_ENVIRONMENT` | ts | implemented |  |
| `envkey/client/SELECT_DEFAULT_ACCOUNT` | ts | implemented |  |
| `envkey/client/SET_AUTH` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/SET_CRYPTO_STATUS` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/SET_DEFAULT_DEVICE_NAME` | ts | implemented |  |
| `envkey/client/SET_DEPLOY_SELF_HOSTED_STATUS` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/client/SET_DEVICE_LOCKOUT` | ts | implemented |  |
| `envkey/client/SET_DEVICE_PASSPHRASE` | ts | implemented |  |
| `envkey/client/SET_EXTERNAL_AUTH_SESSION_RESULT` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/SET_IMPORT_ORG_STATUS` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/SET_MISSING_ENVS` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/SET_TRUSTED_ROOT_PUBKEY` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/SET_UI_LAST_SELECTED_ACCOUNT_ID` | ts | implemented |  |
| `envkey/client/SET_UI_LAST_SELECTED_URL` | ts | implemented |  |
| `envkey/client/SIGN_IN_PENDING_SELF_HOSTED` | ts | excluded | self-hosted deployment flow is intentionally unported |
| `envkey/client/SIGN_OUT` | ts | implemented |  |
| `envkey/client/SKIP_SELF_HOSTED_UPGRADE_FOR_NOW` | ts | implemented |  |
| `envkey/client/START_V1_UPGRADE` | ts | implemented |  |
| `envkey/client/UNLOCK_DEVICE` | ts | implemented |  |
| `envkey/client/UPDATE_ENTRY` | ts | implemented |  |
| `envkey/client/UPDATE_ENTRY_ROW` | ts | implemented |  |
| `envkey/client/UPDATE_ENTRY_VAL` | ts | implemented |  |
| `envkey/client/UPDATE_USER_ROLES` | ts | implemented |  |
| `envkey/client/UPLOAD_ENVS` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/V1_CLIENT_ALIVE` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/VERIFIED_SIGNED_TRUSTED_ROOT_PUBKEY` | ts | excluded | not dispatched by this core; classified for the contract inventory |
| `envkey/client/WAIT_FOR_EXTERNAL_AUTH` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/WAIT_FOR_INVITE_EXTERNAL_AUTH` | ts | excluded | external-auth/SSO surface is enterprise/cloud only |
| `envkey/client/SET_ACCOUNT_HOST` | go | go-only |  |

| Route | Source | Status |
| --- | --- | --- |
| `GET /alive` | ts | implemented |
| `GET /state` | ts | implemented |
| `GET /stop` | ts | implemented |
| `GET /v1-alive` | ts | implemented |
| `GET /v1-upgrade-status` | ts | implemented |
| `POST /action` | ts | implemented |
| `POST /log` | go | go-only |
| `POST /report-error` | go | go-only |

| WS type | Source | Status | Reason |
| --- | --- | --- | --- |
| `closing` | ts | implemented | |
| `diffs` | ts | implemented | |
| `envActionStatus` | ts | excluded | progress frame; Go core does not emit it (documented parity note) |
| `importStatus` | ts | excluded | progress frame; Go core does not emit it (documented parity note) |
| `update` | ts | implemented | |
