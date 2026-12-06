package cmd

import (
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
)

// writeEnvKeyTable mirrors lib/args.ts writeEnvKeyTable: one row per server or
// local key, grouped by environment (parents before their branches).
func writeEnvKeyTable(g coreproc.Graph, keyables []coreproc.Obj, envParentID string) string {
	table := &clitable.Table{
		Head:      []clitable.Cell{{Content: "Environment"}, {Content: "Key Name"}, {Content: "Key"}},
		ColWidths: []int{25, 40, 15},
	}
	type group struct {
		id   string
		envs []coreproc.Obj
	}
	groups := []*group{}
	byID := map[string]*group{}
	for _, env := range g.Environments() {
		if env.EnvParentID != envParentID {
			continue
		}
		key := env.ID
		if env.IsSub {
			key = env.ParentEnvironmentID
		}
		if _, ok := byID[key]; !ok {
			gg := &group{id: key}
			byID[key] = gg
			groups = append(groups, gg)
		}
		byID[key].envs = append(byID[key].envs, env)
	}
	generated := g.GeneratedEnvkeys()
	for _, gg := range groups {
		envs := gg.envs
		sort.SliceStable(envs, func(i, j int) bool {
			ri, rj := -1, -1
			if envs[i].IsSub {
				ri = 1
			}
			if envs[j].IsSub {
				rj = 1
			}
			return ri < rj
		})
		for _, env := range envs {
			envName := g.EnvName(env.ID)
			if env.IsSub {
				envName = g.EnvName(env.ParentEnvironmentID) + "\n ├──" + envName
			}
			keys := []coreproc.Obj{}
			for _, k := range keyables {
				if k.EnvironmentID == env.ID {
					keys = append(keys, k)
				}
			}
			sort.SliceStable(keys, func(i, j int) bool {
				if keys[i].Name != keys[j].Name {
					return keys[i].Name < keys[j].Name
				}
				return keys[i].ID < keys[j].ID
			})
			if len(keys) == 0 {
				continue
			}
			for _, k := range keys {
				keyDisplay := "<revoked>"
				for _, gen := range generated {
					if gen.KeyableParentID == k.ID {
						keyDisplay = gen.EnvkeyShort + "****"
						break
					}
				}
				table.Rows = append(table.Rows, []clitable.Cell{
					{Content: envName},
					{Content: k.Name},
					{Content: keyDisplay},
				})
			}
		}
	}
	return table.String()
}

// keyableFullKey joins the generated key parts; self-hosted hosts append the
// host url (lib/... `[envkeyIdPart, encryptionKey, hostUrl].filter(Boolean)`).
func keyableFullKey(gen coreproc.GeneratedEnvkey, auth *coreproc.Auth) string {
	parts := []string{gen.EnvkeyIDPart, gen.EncryptionKey}
	if auth != nil && auth.HostType == "self-hosted" && auth.HostURL != "" {
		parts = append(parts, auth.HostURL)
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "-")
}
