package cmd

// Helpers for blocks connect/disconnect/delete. They mirror
// core/src/lib/graph/authz/{authorizers,scopes}/blocks.ts and
// lib/args.ts appsConnectBlockMustValidate.

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

// blocksxFindAppBlock mirrors getAppBlocksByComposite for one pair.
func blocksxFindAppBlock(g coreproc.Graph, appID, blockID string) *coreproc.Obj {
	for _, o := range g {
		if o.Type == coreproc.TypeAppBlock && o.AppID == appID && o.BlockID == blockID {
			copy := o
			return &copy
		}
	}
	return nil
}

// blocksxAppBlocks returns every appBlock in graphTypes order.
func blocksxAppBlocks(g coreproc.Graph) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, o := range g {
		if o.Type == coreproc.TypeAppBlock {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ki, kj := out[i].CreatedAt, out[j].CreatedAt
		if out[i].OrderIndex != nil {
			ki = *out[i].OrderIndex
		}
		if out[j].OrderIndex != nil {
			kj = *out[j].OrderIndex
		}
		if ki != kj {
			return ki < kj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// blocksxCanDeleteBlock mirrors authz.canDeleteBlock.
func blocksxCanDeleteBlock(g coreproc.Graph, userID, blockID string) bool {
	if _, _, perms := keysxAuthorizedUser(g, userID); perms == nil {
		return false
	}
	block, ok := g[blockID]
	if !ok || block.Type != coreproc.TypeBlock {
		return false
	}
	return g.HasOrgPermission(userID, "blocks_delete")
}

// blocksxCanConnectBlock mirrors authz.canConnectBlock.
func blocksxCanConnectBlock(g coreproc.Graph, userID, appID, blockID string) bool {
	_, _, perms := keysxAuthorizedUser(g, userID)
	if perms == nil {
		return false
	}
	app, ok := g[appID]
	if !ok || app.Type != coreproc.TypeApp {
		return false
	}
	block, ok := g[blockID]
	if !ok || block.Type != coreproc.TypeBlock {
		return false
	}
	if blocksxFindAppBlock(g, app.ID, block.ID) != nil {
		return false
	}
	if !perms["blocks_manage_connections_permitted"] ||
		!g.HasAllAppPermissions(userID, appID, "app_manage_blocks") {
		return false
	}
	for _, env := range g.ConnectedBlockEnvironmentsForApp(appID, blockID, "", "") {
		if !g.EnvPermissions(userID, env.ID)["write"] {
			return false
		}
	}
	return true
}

// blocksxCanDisconnectBlock mirrors authz.canDisconnectBlock.
func blocksxCanDisconnectBlock(g coreproc.Graph, userID, appBlockID string) bool {
	_, _, perms := keysxAuthorizedUser(g, userID)
	if perms == nil {
		return false
	}
	existing, ok := g[appBlockID]
	if !ok || existing.Type != coreproc.TypeAppBlock {
		return false
	}
	if _, ok := g[existing.AppID]; !ok {
		return false
	}
	if _, ok := g[existing.BlockID]; !ok {
		return false
	}
	return perms["blocks_manage_connections_permitted"] &&
		g.HasAllAppPermissions(userID, existing.AppID, "app_manage_blocks")
}

// blocksxConnectableBlocksForApp mirrors getConnectableBlocksForApp.
func blocksxConnectableBlocksForApp(g coreproc.Graph, userID, appID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, block := range g.Blocks() {
		if blocksxCanConnectBlock(g, userID, appID, block.ID) {
			out = append(out, block)
		}
	}
	return out
}

// blocksxDisconnectableBlocksForApp mirrors getDisconnectableBlocksForApp.
func blocksxDisconnectableBlocksForApp(g coreproc.Graph, userID, appID string) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, block := range g.Blocks() {
		existing := blocksxFindAppBlock(g, appID, block.ID)
		if existing != nil && blocksxCanDisconnectBlock(g, userID, existing.ID) {
			out = append(out, block)
		}
	}
	return out
}

// blocksxValidateConnectPair mirrors lib/args.ts appsConnectBlockMustValidate.
func blocksxValidateConnectPair(g coreproc.Graph, appName, blockName string) (*coreproc.Obj, *coreproc.Obj, *coreproc.Obj, error) {
	app := g.App(appName)
	block := g.FindBlock(blockName)
	if app == nil {
		message := fmt.Sprintf("The app %s does not exist, or you don't have access.", appName)
		for _, b := range g.Blocks() {
			if b.Name == appName {
				message += "\nHint: there is a block named " + appName
				break
			}
		}
		return nil, nil, nil, fmt.Errorf("%s", message)
	}
	if block == nil {
		message := fmt.Sprintf("The block %s does not exist, or you don't have access.", blockName)
		for _, a := range g.Apps() {
			if a.Name == blockName {
				message += "\nHint: there is an app named " + blockName
				break
			}
		}
		return nil, nil, nil, fmt.Errorf("%s", message)
	}
	return app, block, blocksxFindAppBlock(g, app.ID, block.ID), nil
}

// blocksxResultPayloadID reads res.resultAction.payload.id (the field
// blocks_cmd/connect.ts reports).
func blocksxResultPayloadID(res *coreproc.DispatchResult) any {
	if res == nil || len(res.ResultAction) == 0 {
		return nil
	}
	var action struct {
		Payload struct {
			ID *string `json:"id"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(res.ResultAction, &action)
	if action.Payload.ID == nil {
		return nil
	}
	return *action.Payload.ID
}
