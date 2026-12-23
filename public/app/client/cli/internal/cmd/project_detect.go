package cmd

// Project detection parity (cli-ts/src/app_detection.ts): ENVKEY is checked
// first, then .envkey/.env while walking up from the working directory.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

type detectedProject struct {
	AccountID     string
	AppID         string
	EnvironmentID string
	LocalKeyID    string
	DotenvkeyFile string
	EnvkeyFromEnv bool
}

func detectProject(st *coreproc.State, cwd string) *detectedProject {
	return detectProjectVerbose(st, cwd, nil)
}

func detectProjectVerbose(st *coreproc.State, cwd string, logf func(string, ...any)) *detectedProject {
	log := func(format string, args ...any) {
		if logf != nil {
			logf(format, args...)
		}
	}
	if st == nil {
		return nil
	}
	if envkey := os.Getenv("ENVKEY"); envkey != "" {
		log("detect app: checking ENVKEY environment variable")
		if detected := detectedFromEnvkey(st, envkey); detected != nil {
			detected.EnvkeyFromEnv = true
			log("detect app: matched ENVKEY environment variable")
			return detected
		}
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return nil
	}
	for {
		dotenvkey := filepath.Join(dir, ".envkey")
		log("detect app: checking for .envkey: %s", dotenvkey)
		if detected := detectedFromDotenvkey(st, dotenvkey); detected != nil {
			log("detect app: found .envkey: %s", dotenvkey)
			return detected
		}
		dotenv := filepath.Join(dir, ".env")
		log("detect app: checking for .env: %s", dotenv)
		if raw, err := os.ReadFile(dotenv); err == nil {
			if envkey := dotenvValue(string(raw), "ENVKEY"); envkey != "" {
				if detected := detectedFromEnvkey(st, envkey); detected != nil {
					log("detect app: found ENVKEY in .env: %s", dotenv)
					return detected
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			log("detect app: no matching app")
			return nil
		}
		dir = parent
	}
}

func detectedFromDotenvkey(st *coreproc.State, path string) *detectedProject {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var file struct {
		OrgID string `json:"orgId"`
		AppID string `json:"appId"`
	}
	if json.Unmarshal(raw, &file) != nil || file.AppID == "" || file.OrgID == "" {
		return nil
	}
	accountID := accountForOrg(st, file.OrgID)
	if accountID == "" {
		return nil
	}
	return &detectedProject{
		AccountID: accountID, AppID: file.AppID, DotenvkeyFile: path,
	}
}

// accountForOrg picks the account for a detected org deterministically: the
// device default when it matches, else the lowest account id. TS relies on
// object insertion order; Go maps have none.
func accountForOrg(st *coreproc.State, orgID string) string {
	if st.DefaultAccountID != "" {
		if auth, ok := st.OrgUserAccounts[st.DefaultAccountID]; ok && auth.OrgID == orgID {
			return st.DefaultAccountID
		}
	}
	ids := []string{}
	for id, auth := range st.OrgUserAccounts {
		if auth.OrgID == orgID {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	sort.Strings(ids)
	return ids[0]
}

func detectedFromEnvkey(st *coreproc.State, envkey string) *detectedProject {
	parts := strings.Split(envkey, "-")
	if len(parts) < 2 || parts[0] == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(parts[0]))
	hash := hex.EncodeToString(sum[:])
	for _, obj := range st.Graph {
		if obj.Type != "generatedEnvkey" || obj.EnvkeyIDPartHash != hash {
			continue
		}
		accountID := st.DefaultAccountID
		if accountID == "" {
			ids := make([]string, 0, len(st.OrgUserAccounts))
			for id := range st.OrgUserAccounts {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			if len(ids) > 0 {
				accountID = ids[0]
			}
		}
		detected := &detectedProject{
			AccountID: accountID, AppID: obj.AppID, EnvironmentID: obj.EnvironmentID,
		}
		if local := st.Graph[obj.KeyableParentID]; local.Type == "localKey" {
			detected.LocalKeyID = obj.KeyableParentID
		}
		return detected
	}
	return nil
}

func dotenvValue(text, key string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(name) == key {
			return strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return ""
}
