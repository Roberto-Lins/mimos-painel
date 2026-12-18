//go:build ajudante

package main

import (
	"fmt"
	"os"
)

// Programa pequeno que fica dentro do Ubuntu.
func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		mcpMain(callThroughSocket)
		return
	}
	if err := runAgent(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
