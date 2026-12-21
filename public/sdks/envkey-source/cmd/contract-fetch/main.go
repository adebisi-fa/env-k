// contract-fetch decrypts a /fetch response with the shared envkey-source
// parser. Input: fetch JSON on stdin. Args: envkey password/encryption key.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/envkey/envkey/public/sdks/envkey-source/parser"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: contract-fetch <encryption-key> < fetch.json")
		os.Exit(2)
	}
	var response parser.FetchResponse
	if err := json.NewDecoder(os.Stdin).Decode(&response); err != nil {
		fmt.Fprintln(os.Stderr, "parse fetch response:", err)
		os.Exit(2)
	}
	env, _, _, _, _, err := response.Parse(os.Args[1], false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "decrypt fetch response:", err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(env); err != nil {
		fmt.Fprintln(os.Stderr, "encode env:", err)
		os.Exit(1)
	}
}
