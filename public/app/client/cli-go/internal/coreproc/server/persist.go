package server

import (
	"encoding/json"
	"sync"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
)

// persistedProcOmit is the persistence.ts omit list: STATE_PERSISTENCE_KEYS is
// every default ProcState key except these (client state slices are never
// persisted; the cloud/v1 fields are process-ephemeral). Keys absent from the
// live proc map are not written — JSON.stringify drops undefined values, so
// this matches the TS bytes.
var persistedProcOmit = map[string]bool{
	"clientStates":             true,
	"networkUnreachable":       true,
	"cloudProducts":            true,
	"cloudPrices":              true,
	"isLoadingCloudProducts":   true,
	"loadCloudProductsError":   true,
	"v1UpgradeAcceptedInvite":  true,
	"v1ClientAliveAt":          true,
	"v1IsUpgrading":            true,
	"v1UpgradeInviteToken":     true,
	"v1UpgradeEncryptionToken": true,
	"v1UpgradeError":           true,
	"v1UpgradeStatus":          true,
	"v1UpgradeAccountId":       true,
}

// persistedAccountKeys are the only account-state fields persistence.ts
// carries over (client_store/index.ts processPersistStateQueue).
var persistedAccountKeys = []string{"pendingEnvUpdates", "pendingEnvsUpdatedAt", "pendingInvites"}

// persistedStateLocked builds the TS persisted state: the State.Persistence
// proc subset plus each account state reduced to the three pending fields
// spread over defaultAccountState. Callers hold s.mu.
func (s *stateStore) persistedStateLocked() map[string]any {
	out := make(map[string]any, len(s.proc)+1)
	for key, value := range s.proc {
		if persistedProcOmit[key] || value == nil {
			continue
		}
		out[key] = value
	}

	accounts := make(map[string]any, len(s.accountStates))
	for accountID, acct := range s.accountStates {
		if acct == nil {
			continue
		}
		cloned, err := deepCopyJSON(s.defaults.Account)
		if err != nil {
			cloned = cloneMap(s.defaults.Account)
		}
		reduced := asMap(cloned)
		for _, key := range persistedAccountKeys {
			if value, ok := acct[key]; ok && value != nil {
				reduced[key] = value
			}
		}
		accounts[accountID] = reduced
	}
	out["accountStates"] = accounts
	return out
}

func (s *stateStore) persistedState() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistedStateLocked()
}

// persister mirrors file_store.ts queuePersistState: writes are serialized in
// a background goroutine, and requests arriving during a write coalesce into
// one follow-up write (the final state is the last state, as with the TS
// queue). A no-op when there is no unlocked device key, exactly like the TS
// put().
type persister struct {
	store *stateStore
	logf  func(string, ...any)

	mu   sync.Mutex // serializes file writes
	wake chan struct{}
	stop chan struct{}
	done chan struct{}

	startOnce sync.Once
	stopOnce  sync.Once
}

func newPersister(store *stateStore, logf func(string, ...any)) *persister {
	return &persister{
		store: store,
		logf:  logf,
		wake:  make(chan struct{}, 1),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
}

func (p *persister) start() {
	if p == nil {
		return
	}
	p.startOnce.Do(func() {
		go func() {
			for {
				select {
				case <-p.wake:
					p.write()
				case <-p.stop:
					p.write()
					close(p.done)
					return
				}
			}
		}()
	})
}

// notify schedules a background write.
func (p *persister) notify() {
	if p == nil {
		return
	}
	select {
	case p.wake <- struct{}{}:
	default: // a write is already queued and will snapshot the latest state
	}
}

// write persists the current state, if the device key is unlocked.
func (p *persister) write() {
	if p == nil || p.store == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	store := p.store
	store.mu.Lock()
	dk := store.deviceKey
	configDir := store.configDir
	var plain []byte
	var marshalErr error
	// Marshal the snapshot while holding store.mu: actions mutate nested maps
	// (orgUserAccounts, accountStates) in place under the same lock, so
	// encoding shared state outside it is a data race. Only the immutable
	// bytes leave the lock.
	if dk != nil && dk.Key != "" && configDir != "" {
		plain, marshalErr = json.Marshal(store.persistedStateLocked())
	}
	store.mu.Unlock()

	// file_store.ts put(): no-op when the device key is missing or locked.
	if dk == nil || dk.Key == "" || configDir == "" {
		return
	}
	if marshalErr != nil {
		p.logf("core process persist: encoding local state: %v", marshalErr)
		return
	}
	if err := state.WriteLocalStateBytes(configDir, dk, plain); err != nil {
		p.logf("core process persist: %v", err)
	}
}

// flush writes synchronously and stops the background loop. Safe to call more
// than once; used by shutdown (mirrors gracefulShutdown's awaited
// processPersistStateQueue).
func (p *persister) flush() {
	if p == nil {
		return
	}
	p.stopOnce.Do(func() {
		close(p.stop)
		p.startOnce.Do(func() {
			// never started: write inline and release the waiter
			p.write()
			close(p.done)
		})
	})
	<-p.done
}
