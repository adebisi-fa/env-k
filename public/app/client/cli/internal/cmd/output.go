package cmd

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
)

// silentFailureError marks errors whose auto-mode rendering is suppressed,
// mirroring TS yargs failFn (cmd.ts): it console.logs the error object, but
// auto mode has disabled console, so stdout stays empty and the exit is 1.
type silentFailureError struct{ err error }

func (e silentFailureError) Error() string  { return e.err.Error() }
func (e silentFailureError) Unwrap() error  { return e.err }
func (e silentFailureError) silentFailure() {}

// errMissingArguments is console_io.ts's disabled-prompt error: an invocation
// that would need to prompt in this non-interactive build. TS routes it through
// yargs failFn, which writes nothing in auto mode.
var errMissingArguments = silentFailureError{errors.New("Missing required arguments or flags")}

func isSilentFailure(err error) bool {
	var marker interface{ silentFailure() }
	return errors.As(err, &marker)
}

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

// errLine mirrors console.error: join args with spaces and write one newline.
// Auto mode discards console output (console_io.ts disables console).
func (a *app) errLine(args ...any) {
	if a.mode != nil && a.mode.IsAuto() {
		return
	}
	fmt.Fprintln(a.err, joinLines(args))
}

// verbosef mirrors app_detection.ts logVerbose: diagnostics only when the
// global --verbose flag is set. Auto mode suppresses it like other console
// output.
func (a *app) verbosef(format string, args ...any) {
	if !a.verbose {
		return
	}
	a.errLine(fmt.Sprintf(format, args...))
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
