package trust_test

// TS -> Go gate for the trust-chain verification port (task 2.3).
//
// testdata/trust_chains.json carries:
//   - the captured root chain signed by the recovery key (real TS artifact),
//   - a multi-hop root replacement built with real TS signJson/signPublicKey
//     (old root R -> intermediate M -> new root N), plus negative variants.
//
// Every rejection has an accepting counterpart in the same fixture, so each
// test can actually fail.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
	"github.com/envkey/envkey/public/sdks/envkey-source/trust"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type trustFixtureEntry struct {
	PubkeyID string               `json:"pubkeyId"`
	Trusted  crypto.TrustedPubkey `json:"trusted"`
}

type trustFixtureIdentity struct {
	ID     string        `json:"id"`
	Pubkey crypto.Pubkey `json:"pubkey"`
}

type trustFixtureReplacement struct {
	Name                      string              `json:"name"`
	Expect                    string              `json:"expect"`
	Description               string              `json:"description"`
	TrustedRoot               crypto.TrustChain   `json:"trustedRoot"`
	ReplacingPubkey           crypto.Pubkey       `json:"replacingPubkey"`
	SignedReplacingTrustChain crypto.SignedData   `json:"signedReplacingTrustChain"`
	Message                   string              `json:"message"`
	Entries                   []trustFixtureEntry `json:"entries"`
}

type trustFixture struct {
	Description string `json:"description"`
	TrustedRoot struct {
		Signed       crypto.SignedData   `json:"signed"`
		SignerPubkey crypto.Pubkey       `json:"signerPubkey"`
		Message      string              `json:"message"`
		Entries      []trustFixtureEntry `json:"entries"`
	} `json:"trustedRoot"`
	Identities   map[string]trustFixtureIdentity `json:"identities"`
	Replacements []trustFixtureReplacement       `json:"replacements"`
}

func loadTrustFixture(t *testing.T) trustFixture {
	t.Helper()
	raw, err := os.ReadFile("../../crypto/testdata/trust_chains.json")
	require.NoError(t, err)
	var fixture trustFixture
	require.NoError(t, json.Unmarshal(raw, &fixture))
	require.NotEmpty(t, fixture.TrustedRoot.Signed.Data)
	require.NotEmpty(t, fixture.Replacements)
	return fixture
}

func entriesToChain(entries []trustFixtureEntry) *crypto.TrustChain {
	chain := &crypto.TrustChain{}
	for _, entry := range entries {
		chain.Entries = append(chain.Entries, crypto.TrustEntry{
			PubkeyID: entry.PubkeyID,
			Trusted:  entry.Trusted,
		})
	}
	return chain
}

// TestVerifyCapturedSignedTrustedRoot proves the captured TS artifact verifies,
// parses in wire order, and is rejected when the signer or bytes change.
func TestVerifyCapturedSignedTrustedRoot(t *testing.T) {
	fixture := loadTrustFixture(t)

	chain, err := trust.VerifySignedTrustChain(&fixture.TrustedRoot.Signed, &fixture.TrustedRoot.SignerPubkey)
	require.NoError(t, err)
	require.Len(t, chain.Entries, len(fixture.TrustedRoot.Entries))
	for i, entry := range chain.Entries {
		assert.Equal(t, fixture.TrustedRoot.Entries[i].PubkeyID, entry.PubkeyID)
		assert.Equal(t, fixture.TrustedRoot.Entries[i].Trusted, entry.Trusted)
	}

	encoded, err := json.Marshal(chain)
	require.NoError(t, err)
	assert.Equal(t, fixture.TrustedRoot.Message, string(encoded),
		"parsed chain must re-serialize to the exact signed JSON")

	t.Run("wrong-signer", func(t *testing.T) {
		wrongSigner := fixture.Identities["deviceSigner"].Pubkey
		_, err := trust.VerifySignedTrustChain(&fixture.TrustedRoot.Signed, &wrongSigner)
		assert.Error(t, err)
	})

	t.Run("tampered-signature", func(t *testing.T) {
		buf, err := base64.StdEncoding.DecodeString(fixture.TrustedRoot.Signed.Data)
		require.NoError(t, err)
		buf[0] ^= 0xff
		tampered := crypto.SignedData{Data: base64.StdEncoding.EncodeToString(buf)}
		_, err = trust.VerifySignedTrustChain(&tampered, &fixture.TrustedRoot.SignerPubkey)
		assert.Error(t, err)
	})

	t.Run("nil-inputs", func(t *testing.T) {
		_, err := trust.VerifySignedTrustChain(nil, &fixture.TrustedRoot.SignerPubkey)
		assert.Error(t, err)
		_, err = trust.VerifySignedTrustChain(&fixture.TrustedRoot.Signed, nil)
		assert.Error(t, err)
	})
}

// TestVerifyRootPubkeyReplacement runs every captured/generated replacement
// case. Accept cases must return nil; reject cases must return an error (and
// the error is logged so the report can show why each failed).
func TestVerifyRootPubkeyReplacement(t *testing.T) {
	fixture := loadTrustFixture(t)
	accepted := 0
	rejected := 0

	for _, replacement := range fixture.Replacements {
		replacement := replacement
		t.Run(replacement.Name, func(t *testing.T) {
			err := trust.VerifyRootPubkeyReplacement(&replacement.TrustedRoot, &trust.RootPubkeyReplacement{
				ReplacingPubkey:           &replacement.ReplacingPubkey,
				SignedReplacingTrustChain: &replacement.SignedReplacingTrustChain,
			})

			switch replacement.Expect {
			case "accept":
				accepted++
				require.NoError(t, err, replacement.Description)
			case "reject":
				rejected++
				require.Error(t, err, replacement.Description)
				t.Logf("rejected as expected: %v", err)

				// The signed bytes are the contract: the same chain parsed
				// from the fixture's reordered message must not verify.
				if replacement.Message != "" {
					reparsed, parseErr := trust.VerifySignedTrustChain(
						&replacement.SignedReplacingTrustChain, &replacement.ReplacingPubkey)
					if parseErr == nil {
						require.Error(t, trust.VerifyPubkeyWithTrustChain(
							&replacement.ReplacingPubkey, &replacement.TrustedRoot, reparsed))
					}
				}
			default:
				t.Fatalf("unknown expectation %q", replacement.Expect)
			}
		})
	}

	assert.Equal(t, 3, accepted, "fixture needs accepting replacements (synthetic, captured-root, invite)")
	assert.Equal(t, len(fixture.Replacements)-3, rejected)
}

// TestForgedRootCasesRejectedForTheRightReason pins the fail-closed hardening:
// TS would accept both of these forged chains; Go must reject them at the
// specific invariant that closes the hole (not merely fail for another reason).
func TestForgedRootCasesRejectedForTheRightReason(t *testing.T) {
	fixture := loadTrustFixture(t)

	expectations := map[string]string{
		"forged-root-tuple":   "root tuple in user trust chain",
		"shadowed-root-entry": "does not match its pubkey hash",
	}
	for name, expected := range expectations {
		name, expected := name, expected
		t.Run(name, func(t *testing.T) {
			var replacement *trustFixtureReplacement
			for i := range fixture.Replacements {
				if fixture.Replacements[i].Name == name {
					replacement = &fixture.Replacements[i]
				}
			}
			require.NotNil(t, replacement, "missing fixture case %q", name)

			err := trust.VerifyRootPubkeyReplacement(&replacement.TrustedRoot, &trust.RootPubkeyReplacement{
				ReplacingPubkey:           &replacement.ReplacingPubkey,
				SignedReplacingTrustChain: &replacement.SignedReplacingTrustChain,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), expected)
		})
	}
}

// TestRejectsNonRootTrustedRootEntry proves the anchor itself is validated:
// a trusted-root map entry that is not a root tuple (or whose id is not its
// pubkey hash) must not be accepted as trust.
func TestRejectsNonRootTrustedRootEntry(t *testing.T) {
	fixture := loadTrustFixture(t)

	var valid *trustFixtureReplacement
	for i := range fixture.Replacements {
		if fixture.Replacements[i].Name == "valid-replacement" {
			valid = &fixture.Replacements[i]
		}
	}
	require.NotNil(t, valid)
	chain, err := trust.VerifySignedTrustChain(&valid.SignedReplacingTrustChain, &valid.ReplacingPubkey)
	require.NoError(t, err)

	oldRoot := fixture.Identities["oldRoot"]
	intermediate := fixture.Identities["intermediate"]

	notRoot := &crypto.TrustChain{Entries: []crypto.TrustEntry{{
		PubkeyID: oldRoot.ID,
		Trusted:  crypto.TrustedPubkey{Type: "recoveryKey", Pubkey: &oldRoot.Pubkey},
	}}}
	err = trust.VerifyPubkeyWithTrustChain(&valid.ReplacingPubkey, notRoot, chain)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a root tuple")

	wrongHash := &crypto.TrustChain{Entries: []crypto.TrustEntry{{
		PubkeyID: oldRoot.ID,
		Trusted:  crypto.TrustedPubkey{Type: "root", Pubkey: &intermediate.Pubkey},
	}}}
	err = trust.VerifyPubkeyWithTrustChain(&valid.ReplacingPubkey, wrongHash, chain)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not match its pubkey hash")
}

// TestVerifyPubkeyWithTrustChainValid proves the chain walk succeeds on the
// valid fixture and fails when the trusted root is missing the anchor.
func TestVerifyPubkeyWithTrustChainValid(t *testing.T) {
	fixture := loadTrustFixture(t)

	var valid *trustFixtureReplacement
	for i := range fixture.Replacements {
		if fixture.Replacements[i].Expect == "accept" {
			valid = &fixture.Replacements[i]
		}
	}
	require.NotNil(t, valid)

	chain, err := trust.VerifySignedTrustChain(&valid.SignedReplacingTrustChain, &valid.ReplacingPubkey)
	require.NoError(t, err)
	require.NoError(t, trust.VerifyPubkeyWithTrustChain(&valid.ReplacingPubkey, &valid.TrustedRoot, chain))

	emptyRoot := &crypto.TrustChain{}
	assert.Error(t, trust.VerifyPubkeyWithTrustChain(&valid.ReplacingPubkey, emptyRoot, chain),
		"a chain that reaches no trusted root must be rejected")

	var broken *trustFixtureReplacement
	for i := range fixture.Replacements {
		if fixture.Replacements[i].Name == "broken-chain-missing-intermediate" {
			broken = &fixture.Replacements[i]
		}
	}
	require.NotNil(t, broken)
	brokenChain, err := trust.VerifySignedTrustChain(&broken.SignedReplacingTrustChain, &broken.ReplacingPubkey)
	require.NoError(t, err)
	assert.Error(t, trust.VerifyPubkeyWithTrustChain(&broken.ReplacingPubkey, &broken.TrustedRoot, brokenChain))
}

// TestPublicKeyHashMatchesTSChainKeys proves the Go pubkey hash matches every
// key the TS oracle used in the captured signed root and replacement chains.
func TestPublicKeyHashMatchesTSChainKeys(t *testing.T) {
	fixture := loadTrustFixture(t)

	for _, entry := range fixture.TrustedRoot.Entries {
		require.NotNil(t, entry.Trusted.Pubkey)
		hash, err := crypto.PubkeyHash(entry.Trusted.Pubkey)
		require.NoError(t, err)
		assert.Equal(t, entry.PubkeyID, hash)
	}

	for _, replacement := range fixture.Replacements {
		if len(replacement.Entries) == 0 {
			continue
		}
		for _, entry := range replacement.Entries {
			require.NotNil(t, entry.Trusted.Pubkey)
			hash, err := crypto.PubkeyHash(entry.Trusted.Pubkey)
			require.NoError(t, err)
			assert.Equal(t, entry.PubkeyID, hash, replacement.Name)
		}
	}
}
