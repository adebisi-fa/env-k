package cmd

// Project detection parity (cli-ts/src/app_detection.ts): ENVKEY is checked
// first, then .envkey/.env while walking up from the working directory.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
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
	if st == nil {
		return nil
	}
	if envkey := os.Getenv("ENVKEY"); envkey != "" {
		if detected := detectedFromEnvkey(st, envkey); detected != nil {
			detected.EnvkeyFromEnv = true
			return detected
		}
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return nil
	}
	for {
		dotenvkey := filepath.Join(dir, ".envkey")
		if detected := detectedFromDotenvkey(st, dotenvkey); detected != nil {
			return detected
		}
		dotenv := filepath.Join(dir, ".env")
		if raw, err := os.ReadFile(dotenv); err == nil {
			if envkey := dotenvValue(string(raw), "ENVKEY"); envkey != "" {
				if detected := detectedFromEnvkey(st, envkey); detected != nil {
					return detected
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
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
	accountID := ""
	for id, auth := range st.OrgUserAccounts {
		if auth.OrgID == file.OrgID {
			accountID = id
			break
		}
	}
	if accountID == "" {
		return nil
	}
	return &detectedProject{
		AccountID: accountID, AppID: file.AppID, DotenvkeyFile: path,
	}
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
			for id := range st.OrgUserAccounts {
				accountID = id
				break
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
