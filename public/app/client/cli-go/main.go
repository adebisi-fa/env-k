// Command envk is the Go port of the EnvKey CLI.
package main

import (
	"os"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/cmd"
)

func main() {
	os.Exit(cmd.Run(cmd.Options{}, os.Args[1:]))
}
