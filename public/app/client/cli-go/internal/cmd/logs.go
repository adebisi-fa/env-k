package cmd

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
	"github.com/spf13/cobra"
)

var orgLoggableTypes = []string{
	"authAction", "fetchMetaAction", "fetchEnvsAction", "fetchEnvkeyAction",
	"fetchLogsAction", "orgAction", "updateEnvsAction", "scimAction",
	"updateFirewallAction", "billingAction",
}

func (a *app) logsCommand() *cobra.Command {
	var (
		host, auth, updates, envUpdates, access, envkeyAccess, clientAccess bool
		serverAccess, localAccess, errorsOnly, noErrors, desc, asc          bool
		page                                                                int
		person, appName, blockName, environment, ips, localOverrides        string
		envkeyShort, from, until                                            string
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "View and filter audit logs",
		RunE: func(*cobra.Command, []string) error {
			return a.runLogs(logsOptions{
				host: host, auth: auth, updates: updates, envUpdates: envUpdates,
				access: access, envkeyAccess: envkeyAccess, clientAccess: clientAccess,
				serverAccess: serverAccess, localAccess: localAccess,
				errorsOnly: errorsOnly, noErrors: noErrors,
				desc: desc, asc: asc, page: page,
				person: person, app: appName, block: blockName,
				environment: environment, ips: ips, localOverrides: localOverrides,
				envkeyShort: envkeyShort, from: from, until: until,
			})
		},
	}
	f := cmd.Flags()
	f.BoolVar(&host, "host", false, "View all logs for all orgs on the host (self-hosted only)")
	f.BoolVar(&auth, "auth", false, "Filter to actions related to authentication and authorization")
	f.BoolVar(&updates, "updates", false, "Filter to all organization changes")
	f.BoolVar(&envUpdates, "env-updates", false, "Filter to environment config changes")
	f.BoolVar(&access, "access", false, "Filter to actions related to any fetch actions")
	f.BoolVar(&envkeyAccess, "envkey-access", false, "Filter to actions related to envkey fetches")
	f.BoolVar(&clientAccess, "client-access", false, "Filter to actions related to user fetches")
	f.BoolVar(&serverAccess, "server-access", false, "Filter to actions related to server envkey fetches")
	f.BoolVar(&localAccess, "local-access", false, "Filter to actions related to local key fetches")
	f.BoolVar(&errorsOnly, "errors", false, "Filter by actions which resulted in errors")
	f.BoolVar(&noErrors, "no-errors", false, "Filter by actions which did not result in errors")
	f.BoolVar(&desc, "desc", false, "Show newest logs first (default)")
	f.BoolVar(&desc, "descending", false, "Show newest logs first (default)")
	f.BoolVar(&asc, "asc", false, "Show oldest logs first")
	f.BoolVar(&asc, "ascending", false, "Show oldest logs first")
	f.IntVarP(&page, "page", "p", 0, "Page number")
	f.StringVarP(&person, "person", "u", "", "Show actions done by, or done to, a specific person")
	f.StringVar(&appName, "app", "", "Show logs for a specific app")
	f.StringVar(&blockName, "block", "", "Show logs for a specific block")
	f.StringVarP(&environment, "environment", "e", "", "Show logs for a specific environment")
	f.StringVar(&ips, "ips", "", "Show logs for IP addresses (comma-separated)")
	f.StringVar(&localOverrides, "local-overrides", "", "Show local override logs for a user")
	f.StringVar(&envkeyShort, "envkey-short", "", "Show logs for a generated envkey by short key")
	f.StringVar(&from, "from", "", "Show logs starting from this date-time")
	f.StringVar(&until, "until", "", "Show logs up to this date-time")
	return cmd
}

type logsOptions struct {
	host, auth, updates, envUpdates, access, envkeyAccess, clientAccess bool
	serverAccess, localAccess, errorsOnly, noErrors, desc, asc          bool
	page                                                                int
	person, app, block, environment, ips, localOverrides                string
	envkeyShort, from, until                                            string
}

func (a *app) runLogs(opts logsOptions) error {
	s, err := a.initCore(true)
	if err != nil {
		return err
	}

	pageSize := 100
	payload := map[string]any{
		"pageNum":  0,
		"pageSize": pageSize,
		"scope":    "org",
		"endsAt":   time.Now().UnixMilli(),
		"sortDesc": opts.desc || !opts.asc,
	}
	if opts.page > 0 {
		payload["pageNum"] = opts.page - 1
	}
	if opts.host {
		payload["scope"] = "host"
	}
	if opts.errorsOnly {
		payload["error"] = true
	} else if opts.noErrors {
		payload["error"] = false
	}

	var loggableTypes []string
	var actionTypes []string
	var targetIDs []string
	if opts.auth {
		loggableTypes = append(loggableTypes, "authAction")
	}
	if opts.updates {
		loggableTypes = append(loggableTypes, "orgAction")
	}
	if opts.access {
		loggableTypes = append(loggableTypes, "fetchMetaAction", "fetchEnvkeyAction")
	}
	if opts.envkeyAccess {
		loggableTypes = append(loggableTypes, "fetchEnvkeyAction")
	}
	if opts.clientAccess {
		loggableTypes = append(loggableTypes, "fetchMetaAction")
	}
	if opts.serverAccess {
		loggableTypes = append(loggableTypes, "fetchEnvkeyAction")
		for _, o := range s.state.Graph {
			if o.Type == "server" {
				targetIDs = append(targetIDs, o.ID)
			}
		}
	}
	if opts.localAccess {
		loggableTypes = append(loggableTypes, "fetchEnvkeyAction")
		for _, o := range s.state.Graph {
			if o.Type == "localKey" {
				targetIDs = append(targetIDs, o.ID)
			}
		}
	}
	if opts.envUpdates {
		actionTypes = append(actionTypes, "envkey/api/UPDATE_ENVS")
	}
	if opts.from != "" {
		if ts := parseLogTime(opts.from); ts != nil {
			payload["startsAt"] = *ts
		}
	}
	if opts.until != "" {
		if ts := parseLogTime(opts.until); ts != nil {
			payload["endsAt"] = *ts
		}
	}
	if opts.environment != "" {
		for _, envParent := range append(s.state.Graph.Apps(), blocksOf(s.state.Graph)...) {
			if env := s.state.Graph.FindEnvironment(envParent.ID, opts.environment); env != nil {
				targetIDs = append(targetIDs, env.ID)
			}
		}
	}
	if opts.person != "" {
		user := s.state.Graph.FindUser(opts.person)
		if user == nil {
			return fmt.Errorf("person not found")
		}
		payload["userIds"] = []string{user.ID}
		targetIDs = append(targetIDs, user.ID)
	}
	if opts.app != "" {
		app := s.state.Graph.App(opts.app)
		if app == nil {
			return fmt.Errorf("app not found")
		}
		for _, env := range s.state.Graph.EnvironmentsByEnvParentID()[app.ID] {
			targetIDs = append(targetIDs, env.ID)
		}
	}
	if opts.block != "" {
		block := s.state.Graph.Block(opts.block)
		if block == nil {
			return fmt.Errorf("block not found")
		}
		for _, env := range s.state.Graph.EnvironmentsByEnvParentID()[block.ID] {
			targetIDs = append(targetIDs, env.ID)
		}
	}
	if opts.envkeyShort != "" {
		found := ""
		for _, o := range s.state.Graph {
			if o.Type == "generatedEnvkey" && o.EnvkeyShort == opts.envkeyShort {
				found = o.ID
				break
			}
		}
		if found == "" {
			return fmt.Errorf("envkey-short not matched to generated envkey")
		}
		targetIDs = append(targetIDs, found)
	}
	if opts.localOverrides != "" {
		if len(targetIDs) == 0 {
			return fmt.Errorf("local-overrides requires a valid app, block, or environment flag")
		}
		user := s.state.Graph.FindUser(opts.localOverrides)
		if user == nil {
			return fmt.Errorf("local-overrides user not found")
		}
		for i, id := range targetIDs {
			targetIDs[i] = id + "|" + user.ID
		}
	}
	if opts.ips != "" {
		payload["ips"] = strings.Split(opts.ips, ",")
	}
	if len(loggableTypes) == 0 {
		loggableTypes = orgLoggableTypes
	}
	payload["loggableTypes"] = loggableTypes
	if len(actionTypes) > 0 {
		payload["actionTypes"] = actionTypes
	}
	if len(targetIDs) > 0 {
		payload["targetIds"] = targetIDs
	}

	if !s.state.Graph.HasOrgPermission(s.auth.UserID, "org_read_logs") {
		return fmt.Errorf("You don't have permission to fetch the logs.")
	}

	first := clonePayload(payload)
	first["pageNum"] = 0
	res, err := s.dispatch(coreproc.Action{Type: "envkey/api/FETCH_LOGS", Payload: first})
	if err != nil {
		return err
	}
	_ = res // the TS command ignores the first failure and reports it in the loop

	totalLogsShown := len(s.state.LoggedActionsWithTxnIDs)
	totalLogsAvailable := s.state.LogsTotalCount
	pages := totalPages(totalLogsAvailable, pageSize)
	a.writeLogSummary(totalLogsShown, totalLogsAvailable, pages)

	for {
		res, err = s.dispatch(coreproc.Action{Type: "envkey/api/FETCH_LOGS", Payload: payload})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Error fetching logs.")
		}
		pageNum, _ := payload["pageNum"].(int)
		if pageNum == 0 {
			totalLogsShown = len(s.state.LoggedActionsWithTxnIDs)
			totalLogsAvailable = s.state.LogsTotalCount
			pages = totalPages(totalLogsAvailable, pageSize)
		}

		if a.auto() {
			if err := a.writeOut(logsJSON(pageNum, pageSize, totalLogsAvailable, pages, s.state.LogActions())); err != nil {
				return err
			}
			return nil
		}

		direction := "most recent first"
		if desc, _ := payload["sortDesc"].(bool); !desc {
			direction = "oldest first"
		}
		pageLabel := fmt.Sprintf("Page %d", pageNum+1)
		if pages != nil {
			pageLabel += fmt.Sprintf(" of %d", *pages)
		}
		a.line(fmt.Sprintf("%s, showing %d rows per page, %s.", pageLabel, totalLogsShown, direction))
		a.line(renderLogsTable(s.state.Graph, s.state.DeletedGraph, s.state.LogActions()))
		break
	}
	return nil
}

func clonePayload(payload map[string]any) map[string]any {
	out := make(map[string]any, len(payload))
	for k, v := range payload {
		out[k] = v
	}
	return out
}

// parseLogTime mirrors lib's dateFromRelativeTime for the forms the CLI
// documents: absolute date-times (RFC3339 / "YYYY-MM-DD HH:MM[:SS]") and
// relative periods such as 120s, 2m, 1h, 1d. Invalid input is omitted, as in
// the TS coerceDate.
func parseLogTime(value string) *int64 {
	value = strings.TrimSpace(value)
	for _, layout := range []string{
		time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			ms := t.UnixMilli()
			return &ms
		}
	}
	if len(value) > 1 {
		unit := value[len(value)-1]
		if n, err := strconv.Atoi(value[:len(value)-1]); err == nil {
			var d time.Duration
			switch unit {
			case 's':
				d = time.Duration(n) * time.Second
			case 'm':
				d = time.Duration(n) * time.Minute
			case 'h':
				d = time.Duration(n) * time.Hour
			case 'd':
				d = time.Duration(n) * 24 * time.Hour
			}
			if d != 0 {
				ms := time.Now().Add(-d).UnixMilli()
				return &ms
			}
		}
	}
	return nil
}

func totalPages(total *int64, pageSize int) *int64 {
	if total == nil || pageSize <= 0 {
		return nil
	}
	pages := (*total + int64(pageSize) - 1) / int64(pageSize)
	return &pages
}

type logSummary struct {
	TotalLogsShown      int    `json:"totalLogsShown"`
	TotalLogsAvailable  *int64 `json:"totalLogsAvailable,omitempty"`
	TotalPagesAvailable *int64 `json:"totalPagesAvailable"`
}

func (a *app) writeLogSummary(shown int, available, pages *int64) {
	if a.auto() {
		return
	}
	raw, err := json.Marshal(logSummary{
		TotalLogsShown:      shown,
		TotalLogsAvailable:  available,
		TotalPagesAvailable: pages,
	})
	if err != nil {
		return
	}
	a.line(string(raw))
}

func logsJSON(pageNum, pageSize int, total, pages *int64, logs []json.RawMessage) cliout.Object {
	fields := cliout.Object{
		{Key: "pageNum", Value: pageNum},
		{Key: "pageSize", Value: pageSize},
	}
	if total != nil {
		fields = append(fields, cliout.Field{Key: "totalCount", Value: *total})
	}
	if pages != nil {
		fields = append(fields, cliout.Field{Key: "totalPages", Value: *pages})
	}
	fields = append(fields, cliout.Field{Key: "logs", Value: logs})
	return fields
}

type loggedAction struct {
	ActorID         string `json:"actorId"`
	ActionType      string `json:"actionType"`
	IP              string `json:"ip"`
	Error           int64  `json:"error"`
	ErrorStatus     *int64 `json:"errorStatus"`
	CreatedAt       int64  `json:"createdAt"`
	GeneratedEnvkey string `json:"generatedEnvkeyId"`
}

func renderLogsTable(graph, deleted coreproc.Graph, logs []json.RawMessage) string {
	table := &clitable.Table{}
	for _, raw := range logs {
		var l loggedAction
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		performedBy := ""
		if l.ActorID != "" {
			actor := graph[l.ActorID]
			if actor.ID == "" {
				actor = deleted[l.ActorID]
			}
			if actor.ID == "" {
				performedBy = "<unknown user>"
			} else if actor.Type == "cliUser" {
				performedBy = "CLI: " + actor.Name
			} else if actor.Type == "orgUser" {
				performedBy = actor.Email
			}
		}
		errText := "OK"
		if l.Error != 0 {
			errText = "Error: "
			if l.ErrorStatus != nil {
				errText += fmt.Sprint(*l.ErrorStatus)
			}
		}
		parts := strings.Split(l.ActionType, "/")
		table.Rows = append(table.Rows, []clitable.Cell{
			{Content: performedBy},
			{Content: time.UnixMilli(l.CreatedAt).Format("2006-01-02 15:04:05.000 MST")},
			{Content: l.IP},
			{Content: parts[len(parts)-1]},
			{Content: errText},
		})
	}
	return table.String()
}

func blocksOf(g coreproc.Graph) []coreproc.Obj {
	out := []coreproc.Obj{}
	for _, o := range g {
		if o.Type == "block" {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
