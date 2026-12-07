# envkey-source

Integrate [EnvKey](https://www.envkey.com) with any language, either in development or on a server, by making your configuration available through the shell as environment variables.

[Read the docs.](https://docs-v2.envkey.com/docs/envkey-source)

## Config write path (Go CLI port)

`crypto/config_envelope.go` and `crypto/write_path.go` add the TS client's
config-encryption write path (used by the Go CLI port; `envkey-source` itself
does not call it):

- `ConfigEnvelope` = per-config random key per part + secretbox blob + key
  wrapped to each keyable's encryption pubkey. `NewConfigEnvelope` (fresh keys,
  `initEnvs`), `SealConfigEnvelope` (reuse keys, pending update), `RotateKeys`
  (new key, re-seal, re-wrap: "rolling keys"), `DecryptBlob`, `UnwrapKey`.
- `GenerateSymmetricKey`, `DeriveKey` (PBKDF2-HMAC-SHA256, 300000 rounds),
  `EncryptSymmetricWithPassphrase` / `DecryptSymmetricWithPassphrase`.

Mapping to the TS oracle (`core_process/src/lib/envs/params.ts`,
`encrypted_keys.ts`; `core/src/lib/crypto/inline.ts`) is documented in the
source. Both directions are gated by committed synthetic fixtures in
`crypto/testdata/` (`ts_to_go.json`, `go_to_ts.json`); regenerate with
`scripts/parity/gen_crypto_fixtures.sh`, prove with
`scripts/parity/prove_crypto_interop.sh`.
