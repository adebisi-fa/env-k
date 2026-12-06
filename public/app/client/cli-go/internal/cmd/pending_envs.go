package cmd

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
)

type pendingFilter struct {
	envParentIDs   map[string]bool
	environmentIDs map[string]bool
	entryKeys      map[string]bool
}

type orderedSet struct {
	order []string
	seen  map[string]bool
}

func newOrderedSet() *orderedSet { return &orderedSet{seen: map[string]bool{}} }

func (s *orderedSet) add(value string) {
	if s.seen[value] {
		return
	}
	s.seen[value] = true
	s.order = append(s.order, value)
}

func (s *orderedSet) size() int { return len(s.order) }

type pendingDetails struct {
	filtered      int
	apps          *orderedSet
	appEnvs       *orderedSet
	appPaths      *orderedSet
	blocks        *orderedSet
	blockEnvs     *orderedSet
	blockPaths    *orderedSet
	diffs         map[string]cliout.Object
	diffOrder     []string
	pendingLocals []string
}

func computePending(st *coreproc.State, filter *pendingFilter) pendingDetails {
	d := pendingDetails{
		apps: newOrderedSet(), appEnvs: newOrderedSet(), appPaths: newOrderedSet(),
		blocks: newOrderedSet(), blockEnvs: newOrderedSet(), blockPaths: newOrderedSet(),
		diffs: map[string]cliout.Object{},
	}
	seenLocal := map[string]bool{}
	for _, action := range st.PendingEnvActions() {
		if strings.Contains(action.EnvironmentID, "|") && !seenLocal[action.EnvironmentID] {
			seenLocal[action.EnvironmentID] = true
			d.pendingLocals = append(d.pendingLocals, action.EnvironmentID)
		}
	}
	for _, action := range st.PendingEnvActions() {
		envParent, ok := st.Graph[action.EnvParentID]
		if !ok {
			continue
		}
		if _, ok := st.Graph[action.EnvironmentID]; !ok {
			parts := strings.SplitN(action.EnvironmentID, "|", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				continue
			}
			if _, ok := st.Graph[parts[0]]; !ok {
				continue
			}
			if _, ok := st.Graph[parts[1]]; !ok {
				continue
			}
		}
		if autoCommitEnabled(st, action.EnvironmentID) {
			continue
		}
		if filter != nil {
			if filter.envParentIDs != nil && !filter.envParentIDs[action.EnvParentID] {
				continue
			}
			if filter.environmentIDs != nil && !filter.environmentIDs[action.EnvironmentID] {
				continue
			}
			if filter.entryKeys != nil {
				matched := false
				for _, key := range action.EntryKeys {
					if filter.entryKeys[key] {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
		}
		d.filtered++

		byKey, exists := d.diffs[action.EnvironmentID]
		if !exists {
			currentCells, _, _ := st.EnvCells(action.EnvironmentID)
			current := make(map[string]any, len(currentCells))
			for key, cell := range currentCells {
				current[key] = cellToAny(cell)
			}
			pendingVars, err := pendingVariables(st, action.EnvParentID, action.EnvironmentID)
			if err != nil {
				continue
			}
			byKey = diffByKey(current, pendingVars, filterEntryKeys(filter))
			if len(byKey) > 0 {
				d.diffs[action.EnvironmentID] = byKey
				d.diffOrder = append(d.diffOrder, action.EnvironmentID)
			}
		}
		if len(byKey) == 0 {
			continue
		}
		if envParent.Type == coreproc.TypeApp {
			d.apps.add(envParent.ID)
			d.appEnvs.add(action.EnvironmentID)
			for _, field := range byKey {
				d.appPaths.add(action.EnvironmentID + "|" + field.Key)
			}
		} else if envParent.Type == coreproc.TypeBlock {
			d.blocks.add(envParent.ID)
			d.blockEnvs.add(action.EnvironmentID)
			for _, field := range byKey {
				d.blockPaths.add(action.EnvironmentID + "|" + field.Key)
			}
		}
	}
	return d
}

func cellToAny(cell coreproc.EnvCell) any {
	out := map[string]any{}
	if cell.Val != nil {
		out["val"] = *cell.Val
	}
	if cell.InheritsEnvironmentID != "" {
		out["inheritsEnvironmentId"] = cell.InheritsEnvironmentID
	}
	if cell.IsEmpty {
		out["isEmpty"] = true
	}
	if cell.IsUndefined {
		out["isUndefined"] = true
	}
	return out
}

func filterEntryKeys(filter *pendingFilter) map[string]bool {
	if filter == nil {
		return nil
	}
	return filter.entryKeys
}

// pendingVariables applies the queued patches for one environment, mirroring
// getPendingEnvWithMeta(state, meta).variables.
func pendingVariables(st *coreproc.State, envParentID, environmentID string) (map[string]any, error) {
	variables, inherits := st.EnvVariables(environmentID)
	doc, err := coreproc.EnvDoc(variables, inherits)
	if err != nil {
		return nil, err
	}
	for _, action := range st.PendingUpdates(envParentID, environmentID) {
		patched, err := coreproc.ApplyPatch(doc, action.Diffs)
		if err != nil {
			return nil, err
		}
		asMap, ok := patched.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("patched environment is not an object")
		}
		doc = asMap
	}
	return coreproc.DocVariables(doc), nil
}

// diffByKey mirrors @core/lib/client getDiffsByKey.
func diffByKey(fromVars, toVars map[string]any, entryKeys map[string]bool) cliout.Object {
	out := cliout.Object{}
	allKeys := []string{}
	seen := map[string]bool{}
	for key := range fromVars {
		if !seen[key] {
			seen[key] = true
			allKeys = append(allKeys, key)
		}
	}
	for key := range toVars {
		if !seen[key] {
			seen[key] = true
			allKeys = append(allKeys, key)
		}
	}
	sort.Strings(allKeys)
	for _, key := range allKeys {
		if entryKeys != nil && !entryKeys[key] {
			continue
		}
		fromVal, hasFrom := fromVars[key]
		toVal, hasTo := toVars[key]
		diff := cliout.Object{}
		switch {
		case hasFrom && !hasTo:
			// TS assigns toValue: undefined; JSON.stringify drops the key.
			diff = append(diff, cliout.Field{Key: "fromValue", Value: fromVal})
		case hasTo && !hasFrom:
			diff = append(diff, cliout.Field{Key: "toValue", Value: toVal})
		case hasFrom && hasTo && !reflect.DeepEqual(fromVal, toVal):
			diff = append(diff,
				cliout.Field{Key: "fromValue", Value: fromVal},
				cliout.Field{Key: "toValue", Value: toVal},
			)
		default:
			continue
		}
		out = append(out, cliout.Field{Key: key, Value: diff})
	}
	return out
}

// getPendingOutput mirrors lib/envs.ts getPending: summary, diff tables, and
// diffsByEnvironmentId.
func getPendingOutput(st *coreproc.State, filter *pendingFilter) (string, string, cliout.Object, bool) {
	d := computePending(st, filter)
	if d.filtered == 0 {
		return "", "", cliout.Object{}, false
	}

	summary := "Updates pending for"
	if d.apps.size() > 0 {
		summary += fmt.Sprintf(" %d app%s (%d environment%s, %d variable%s)",
			d.apps.size(), plural(d.apps.size()),
			d.appEnvs.size(), plural(d.appEnvs.size()),
			d.appPaths.size(), plural(d.appPaths.size()))
		if d.blocks.size() > 0 {
			summary += " and "
		}
	}
	if d.blocks.size() > 0 {
		summary += fmt.Sprintf("%d block%s (%d environment%s, %d variable%s)",
			d.blocks.size(), plural(d.blocks.size()),
			d.blockEnvs.size(), plural(d.blockEnvs.size()),
			d.blockPaths.size(), plural(d.blockPaths.size()))
	}
	summary += ":"

	tables := []string{}
	for _, envParentID := range append(append([]string{}, d.apps.order...), d.blocks.order...) {
		table := &clitable.Table{ColWidths: []int{24, 32, 32}}
		envParent := st.Graph[envParentID]
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: envParent.Name, ColSpan: 3},
		})
		byParent := st.Graph.SubEnvironmentsByParentID()
		for _, env := range st.Graph.EnvironmentsByEnvParentID()[envParentID] {
			if env.IsSub {
				continue
			}
			name := strings.ToLower(st.Graph.EnvName(env.ID))
			if diffs, ok := d.diffs[env.ID]; ok {
				table.Rows = append(table.Rows, []clitable.Cell{
					{Content: name, ColSpan: 3},
				})
				pushDiffRows(st, table, diffs)
			}
			for _, sub := range byParent[env.ID] {
				if diffs, ok := d.diffs[sub.ID]; ok {
					table.Rows = append(table.Rows, []clitable.Cell{
						{Content: name + " → " + strings.ToLower(sub.SubName), ColSpan: 3},
					})
					pushDiffRows(st, table, diffs)
				}
			}
		}
		for _, localID := range d.pendingLocals {
			if diffs, ok := d.diffs[localID]; ok {
				table.Rows = append(table.Rows, []clitable.Cell{
					{Content: envOrLocalsName(st.Graph, localID), ColSpan: 3},
				})
				pushDiffRows(st, table, diffs)
			}
		}
		tables = append(tables, table.String())
	}

	diffs := cliout.Object{}
	for _, envID := range d.diffOrder {
		diffs = append(diffs, cliout.Field{Key: envID, Value: d.diffs[envID]})
	}
	return summary, strings.Join(tables, "\n\n"), diffs, true
}

// pushDiffRows mirrors lib/envs.ts pushDiffRows (keys sorted, from/to cells
// centered).
func pushDiffRows(st *coreproc.State, table *clitable.Table, diffs cliout.Object) {
	keys := make([]string, 0, len(diffs))
	byKey := map[string]cliout.Object{}
	for _, field := range diffs {
		keys = append(keys, field.Key)
		byKey[field.Key] = field.Value.(cliout.Object)
	}
	sort.Strings(keys)
	for _, key := range keys {
		diff := byKey[key]
		var fromValue, toValue any
		for _, field := range diff {
			switch field.Key {
			case "fromValue":
				fromValue = field.Value
			case "toValue":
				toValue = field.Value
			}
		}
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: key},
			{Content: "🚫 " + cellDisplay(st.Graph, fromValue), HAlign: clitable.AlignCenter, SetHAlign: true},
			{Content: "→ " + cellDisplay(st.Graph, toValue), HAlign: clitable.AlignCenter, SetHAlign: true},
		})
	}
}

// cellDisplay mirrors getEnvWithMetaCellDisplay for generic cell objects.
func cellDisplay(g coreproc.Graph, value any) string {
	cell, ok := value.(map[string]any)
	if !ok || cell == nil {
		return "undefined"
	}
	if inherits, ok := cell["inheritsEnvironmentId"].(string); ok && inherits != "" {
		return "inherits:" + strings.ToLower(g.EnvName(inherits))
	}
	if isUndefined, _ := cell["isUndefined"].(bool); isUndefined {
		return "undefined"
	}
	if isEmpty, _ := cell["isEmpty"].(bool); isEmpty {
		return "empty string"
	}
	if val, ok := cell["val"].(string); ok && val != "" {
		return val
	}
	return "undefined"
}

// envOrLocalsName mirrors graph.getEnvironmentName for local-override
// composites ("<first initial>. <last> Locals").
func envOrLocalsName(g coreproc.Graph, environmentOrLocalsID string) string {
	if _, ok := g[environmentOrLocalsID]; ok {
		return g.EnvName(environmentOrLocalsID)
	}
	parts := strings.SplitN(environmentOrLocalsID, "|", 2)
	if len(parts) != 2 {
		return ""
	}
	if user := g.OrgUser(parts[1]); user != nil {
		first := ""
		if user.FirstName != "" {
			first = user.FirstName[:1] + "."
		}
		return first + " " + user.LastName + " Locals"
	}
	if user := g.FindCliUser(parts[1]); user != nil {
		return user.Name + " Locals"
	}
	return ""
}
