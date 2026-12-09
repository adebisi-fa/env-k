package server

// CLEAR_LOGS / FETCH_LOGS — the Logs page. Mirrors core_process
// handlers/logs.ts. The API call is a plain proxy; the client-slice producers
// are the data path: the UI renders log rows from
// loggedActionsWithTransactionIds and paginates on logsTotalCount, both read
// from the merged core state, so the response diffs carry the page to the UI.

import (
	"errors"
)

const (
	actionClearLogs = "envkey/client/CLEAR_LOGS"
	actionFetchLogs = "envkey/api/FETCH_LOGS"
)

// clearLogs mirrors the CLEAR_LOGS stateProducer (exact field list). The log
// fields are client-slice keys (defaultClientState), so writes go to the
// acting client's slice — proc writes would be shadowed by the client slice
// in the snapshot merge.
func (s *stateStore) clearLogs(clientID string) {
	c := s.clientSlice(clientID)
	c["loggedActionsWithTransactionIds"] = []any{}
	c["deletedGraph"] = map[string]any{}
	c["logIps"] = []any{}
	delete(c, "fetchLogParams")
	delete(c, "fetchLogsError")
	delete(c, "logsTotalCount")
}

// fetchLogs mirrors the FETCH_LOGS apiRequestAction: stateProducer before the
// request, successStateProducer after. TS's failureStateProducer sets
// fetchLogsError/deletedGraph/logIps, but the Go failure response carries no
// diffs, so the UI could not observe them — the error dialog is the failure UX.
func (s *stateStore) fetchLogs(accountID, clientID string, payload map[string]any, client any, api apiPoster) (map[string]any, error) {
	if s.ensureAccount(accountID) == nil {
		return nil, errors.New("Action requires authentication.")
	}
	c := s.clientSlice(clientID)
	pageNum, _ := numberInt(payload["pageNum"])

	// stateProducer: a pageNum-0 fetch with changed params resets the page.
	params := map[string]any{}
	for k, v := range payload {
		if k != "pageNum" {
			params[k] = v
		}
	}
	if pageNum == 0 {
		if prev, ok := c["fetchLogParams"]; ok && !jsonEqual(prev, params) {
			c["loggedActionsWithTransactionIds"] = []any{}
			delete(c, "logsTotalCount")
			delete(c, "logsCountReachedLimit")
		}
	}
	c["isFetchingLogs"] = true
	defer delete(c, "isFetchingLogs")

	res, err := api.postAPIAction(s, accountID, "envkey/api/FETCH_LOGS", payload,
		client, []string{"fetchLogsAction"}, nil, nil)
	if err != nil {
		return nil, err
	}

	// successStateProducer: append this page's transactions, grouped by
	// transaction id in first-seen order (R.toPairs(R.groupBy(...))).
	order := []string{}
	groups := map[string][]any{}
	for _, raw := range asSlice(res["logs"]) {
		tx := asString(asMap(raw)["transactionId"])
		if _, seen := groups[tx]; !seen {
			order = append(order, tx)
		}
		groups[tx] = append(groups[tx], raw)
	}
	pairs := asSlice(c["loggedActionsWithTransactionIds"])
	for _, tx := range order {
		pairs = append(pairs, []any{tx, groups[tx]})
	}
	c["loggedActionsWithTransactionIds"] = pairs

	if pageNum == 0 {
		setOrDelete(c, "logsTotalCount", res["totalCount"])
		setOrDelete(c, "logsCountReachedLimit", res["countReachedLimit"])
		deletedGraph := asMap(res["deletedGraph"])
		if deletedGraph == nil {
			deletedGraph = map[string]any{}
		}
		c["deletedGraph"] = deletedGraph
		ips := asSlice(res["ips"])
		if ips == nil {
			ips = []any{}
		}
		c["logIps"] = ips
		c["fetchLogParams"] = params
	}
	return res, nil
}
