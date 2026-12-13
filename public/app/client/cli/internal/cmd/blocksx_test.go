package cmd

import (
	"strings"
	"testing"
)

// blocksxState extends keysxState with a second block and one existing
// app→block connection (orderIndex 1).
func blocksxState() map[string]any {
	state := keysxState()
	graph := state["graph"].(map[string]any)
	graph["b2"] = map[string]any{
		"type": "block", "id": "b2", "name": "parity-block-two", "createdAt": 3,
	}
	graph["ab1"] = map[string]any{
		"type": "appBlock", "id": "ab1", "appId": "a1", "blockId": "b1",
		"orderIndex": 1, "createdAt": 8,
	}
	return state
}

func TestBlocksConnectDispatch(t *testing.T) {
	state := blocksxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"blocks", "connect", "parity-app", "parity-block-two", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/client/CONNECT_BLOCKS" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload),
		`[{"appId":"a1","blockId":"b2","orderIndex":2}]`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true,"appId":"a1","blockId":"b2"}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestBlocksConnectAlreadyConnected(t *testing.T) {
	state := blocksxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"blocks", "connect", "parity-app", "parity-block", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("unexpected dispatch: %+v", *actions)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestBlocksDisconnectDispatch(t *testing.T) {
	state := blocksxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"blocks", "disconnect", "parity-app", "parity-block", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DISCONNECT_BLOCK" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload), `{"id":"ab1"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestBlocksDisconnectNotConnected(t *testing.T) {
	state := blocksxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"blocks", "disconnect", "parity-app", "parity-block-two", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 0 {
		t.Fatalf("unexpected dispatch: %+v", *actions)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestBlocksDeleteDispatch(t *testing.T) {
	state := blocksxState()
	srv, actions := writeFakeCore(t, state, nil, nil)
	stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"blocks", "delete", "parity-block", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(*actions) != 1 || (*actions)[0].Type != "envkey/api/DELETE_BLOCK" {
		t.Fatalf("actions = %+v", *actions)
	}
	if got, want := payloadJSON(t, (*actions)[0].Payload), `{"id":"b1"}`; got != want {
		t.Fatalf("payload = %s, want %s", got, want)
	}
	if stdout != `{"ok":true}`+"\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestBlocksWriteErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "connect permission",
			args: []string{"--account", "parity-basic@parity.local", "blocks", "connect", "parity-app", "parity-block-two", "--json"},
			want: "There are no blocks available for you to connect to this app, or you don't have permission.",
		},
		{
			name: "disconnect permission",
			args: []string{"--account", "parity-basic@parity.local", "blocks", "disconnect", "parity-app", "parity-block", "--json"},
			want: "There are no blocks that you can disconnect from this app.",
		},
		{
			name: "delete permission",
			args: []string{"--account", "parity-basic@parity.local", "blocks", "delete", "parity-block", "--json"},
			want: "There are no blocks for which you have permission to delete.",
		},
		{
			name: "delete not found",
			args: []string{"blocks", "delete", "nope", "--json"},
			want: "Block not found.",
		},
		{
			name: "connect unknown block",
			args: []string{"blocks", "connect", "parity-app", "nope", "--json"},
			want: "The block nope does not exist, or you don't have access.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := blocksxState()
			srv, actions := writeFakeCore(t, state, nil, nil)
			stdout, stderr, code := runWithFakeCore(t, srv.URL, tempConfig(t), tc.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (stdout %q stderr %q)", code, stdout, stderr)
			}
			if len(*actions) != 0 {
				t.Fatalf("unexpected dispatch: %+v", *actions)
			}
			if got := keysxAutoError(t, stdout); !strings.Contains(got, tc.want) {
				t.Fatalf("error = %q, want contains %q", got, tc.want)
			}
		})
	}
}
