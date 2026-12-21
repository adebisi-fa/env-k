package cmd

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/clitable"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/spf13/cobra"
)

// logTerminalRows is the page-size seam. TS reads process.stdout.rows; this
// reads the terminal size when stdout is a TTY and falls back to 24 for
// non-TTY invocations (tests, pipes).
var logTerminalRows = func() int {
	if rows, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && rows > 0 {
		return rows
	}
	return 24
}

func logsPageSize(auto bool) int {
	if auto {
		return 100
	}
	rows := logTerminalRows()
	if rows <= 0 {
		rows = 24
	}
	return rows / 2 / 2
}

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
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			opts := logsOptions{
				host: host, auth: auth, updates: updates, envUpdates: envUpdates,
				access: access, envkeyAccess: envkeyAccess, clientAccess: clientAccess,
				serverAccess: serverAccess, localAccess: localAccess,
				errorsOnly: errorsOnly, noErrors: noErrors,
				desc: desc, asc: asc, page: page,
				person: person, app: appName, block: blockName,
				environment: environment, ips: ips, localOverrides: localOverrides,
				envkeyShort: envkeyShort, from: from, until: until,
			}
			if err := validateLogsOptions(opts); err != nil {
				return err
			}
			return a.runLogs(opts)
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
	f.BoolVar(&errorsOnly, "error", false, "alias for --errors")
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
	f.StringVar(&ips, "ip", "", "alias for --ips")
	f.StringVar(&localOverrides, "local-overrides", "", "Show local override logs for a user")
	f.StringVar(&localOverrides, "locals", "", "alias for --local-overrides")
	f.StringVar(&envkeyShort, "envkey-short", "", "Show logs for a generated envkey by short key")
	f.StringVar(&from, "from", "", "Show logs starting from this date-time")
	f.StringVar(&from, "start-time", "", "alias for --from")
	f.StringVar(&until, "until", "", "Show logs up to this date-time")
	f.StringVar(&until, "end-time", "", "alias for --until")
	return cmd
}

// validateLogsOptions mirrors the yargs conflicts declared in
// cli-ts/src/commands/logs.ts. yargs rejects these before the handler runs.
func validateLogsOptions(o logsOptions) error {
	if err := logsConflict("errors", o.errorsOnly, "no-errors", o.noErrors); err != nil {
		return err
	}
	for _, filter := range []struct {
		name string
		set  bool
	}{
		{"auth", o.auth},
		{"updates", o.updates},
		{"access", o.access},
		{"envkey-access", o.envkeyAccess},
		{"client-access", o.clientAccess},
		{"server-access", o.serverAccess},
		{"local-access", o.localAccess},
	} {
		if err := logsConflict("host", o.host, filter.name, filter.set); err != nil {
			return err
		}
	}
	if err := logsConflict("envkey-access", o.envkeyAccess, "client-access", o.clientAccess); err != nil {
		return err
	}
	if err := logsConflict("server-access", o.serverAccess, "local-access", o.localAccess); err != nil {
		return err
	}
	for _, filter := range []struct {
		name string
		set  bool
	}{
		{"auth", o.auth},
		{"updates", o.updates},
		{"access", o.access},
		{"envkey-access", o.envkeyAccess},
		{"client-access", o.clientAccess},
	} {
		if err := logsConflict("server-access", o.serverAccess, filter.name, filter.set); err != nil {
			return err
		}
		if err := logsConflict("local-access", o.localAccess, filter.name, filter.set); err != nil {
			return err
		}
	}
	if err := logsConflict("person", o.person != "", "app", o.app != ""); err != nil {
		return err
	}
	if err := logsConflict("person", o.person != "", "block", o.block != ""); err != nil {
		return err
	}
	if err := logsConflict("person", o.person != "", "environment", o.environment != ""); err != nil {
		return err
	}
	if err := logsConflict("desc", o.desc, "asc", o.asc); err != nil {
		return err
	}
	if err := logsConflict("app", o.app != "", "block", o.block != ""); err != nil {
		return err
	}
	if err := logsConflict("envkey-short", o.envkeyShort != "", "person", o.person != ""); err != nil {
		return err
	}
	if err := logsConflict("envkey-short", o.envkeyShort != "", "local-overrides", o.localOverrides != ""); err != nil {
		return err
	}
	if err := logsConflict("envkey-short", o.envkeyShort != "", "ips", o.ips != ""); err != nil {
		return err
	}
	return nil
}

func logsConflict(aName string, a bool, bName string, b bool) error {
	if a && b {
		return fmt.Errorf("the --%s flag cannot be used with --%s", aName, bName)
	}
	return nil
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
	// TS's exitWrapper clears the log page on every exit after display/error.
	defer func() {
		_, _ = s.dispatch(coreproc.Action{Type: "envkey/client/CLEAR_LOGS"})
	}()

	pageSize := logsPageSize(a.auto())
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
	var userIDs []string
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
		userIDs = append(userIDs, user.ID)
		payload["userIds"] = userIDs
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

	authzParams := coreproc.LogsAuthzParams{
		LoggableTypes: loggableTypes,
		UserIDs:       userIDs,
		TargetIDs:     targetIDs,
	}
	if !s.state.Graph.CanFetchLogs(s.auth.UserID, s.auth.OrgID, authzParams) {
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

// parseLogTime mirrors dateFromRelativeTime in core/src/lib/utils/date.ts:
// absolute date-times fall back to moment.utc parsing, and relative periods
// accept decimals, plurals and case-insensitive units. Invalid input is
// omitted, as in the TS coerceDate.
func parseLogTime(value string) *int64 {
	return parseLogTimeAt(value, time.Now())
}

func parseLogTimeAt(value string, now time.Time) *int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	beginPeriod := -1
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			beginPeriod = i
			break
		}
	}
	if beginPeriod < 0 {
		return parseAbsoluteLogTime(value)
	}
	amount, err := strconv.ParseFloat(value[:beginPeriod], 64)
	if err != nil || amount == 0 || math.IsNaN(amount) {
		return parseAbsoluteLogTime(value)
	}
	base := now.UTC()
	var t time.Time
	switch strings.ToLower(value[beginPeriod:]) {
	case "mo", "mon", "month", "months":
		t = base.AddDate(0, -int(math.Round(amount)), 0)
	case "d", "day", "days":
		t = base.AddDate(0, 0, -int(math.Round(amount)))
	case "h", "hr", "hour", "hours":
		t = base.Add(-time.Duration(amount * float64(time.Hour)))
	case "m", "min", "mins", "minute", "minutes":
		t = base.Add(-time.Duration(amount * float64(time.Minute)))
	case "s", "secs", "second", "seconds":
		t = base.Add(-time.Duration(amount * float64(time.Second)))
	default:
		return parseAbsoluteLogTime(value)
	}
	ms := t.UnixMilli()
	return &ms
}

// parseAbsoluteLogTime is the moment.utc fallback for non-relative input.
func parseAbsoluteLogTime(value string) *int64 {
	for _, layout := range []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02 15:04:05.000", "2006-01-02 15:04:05",
		"2006-01-02T15:04:05", "2006-01-02 15:04",
		"2006-01-02T15:04", "2006-01-02",
		time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822,
	} {
		if t, err := time.Parse(layout, value); err == nil {
			ms := t.UnixMilli()
			return &ms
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
