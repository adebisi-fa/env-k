package cmd

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cliout"
)

// errMissingArguments is console_io.ts's disabled-prompt error: a non-auto
// invocation that would need to prompt in this non-interactive build.
var errMissingArguments = errors.New("Missing required arguments or flags")

// errNoTeamsPermission mirrors teams_cmd/list.ts's permission failure.
var errNoTeamsPermission = errors.New("You don't have permission to list teams.")

func itoa(n int) string { return strconv.Itoa(n) }

// line mirrors console.log: join args with spaces and write one newline. In
// auto mode console output is discarded (console_io.ts disables console).
func (a *app) line(args ...any) {
	if a.mode != nil && a.mode.IsAuto() {
		return
	}
	fmt.Fprintln(a.out, joinLines(args))
}

// succeed implements lib/process.ts exit(0): in auto mode an unwritten result
// emits {"ok":true}.
func (a *app) succeed() error {
	if a.mode != nil && a.mode.IsAuto() && !a.mode.HasWritten() {
		return a.mode.Out(nil)
	}
	return nil
}

// out writes an auto-mode success object.
func (a *app) writeOut(fields cliout.Object) error {
	if a.mode == nil {
		return nil
	}
	return a.mode.Out(fields)
}

// spinnerStart matches the one spinner frame the TS CLI writes to stderr in a
// non-TTY capture (`ora({spinner:"line"})` renders "- <text>"). Auto mode
// suppresses spinners. Only the spinner paths whose fixture captured the frame
// call this; see the task report for the envs/show note.
func (a *app) spinnerStart(text string) {
	if a.mode != nil && a.mode.IsAuto() {
		return
	}
	fmt.Fprintf(a.err, "- %s\n", text)
}

// auto reports auto mode without nil checks.
func (a *app) auto() bool {
	return a.mode != nil && a.mode.IsAuto()
}
