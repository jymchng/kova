// Command frontdump is stage-0's side of the front-end parity protocol.
//
// It reads the mode and the file list from stdin and writes one block per file
// to stdout, so the Kova front end can be diffed against it byte for byte. The
// format is specified in compiler/PARITY.md.
//
// Usage:
//
//	printf 'MODE both\nstd/runtime/io.kova\n' | ./frontdump
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	mode := "both"
	first := true
	status := 0
	for {
		line, err := in.ReadString('\n')
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")
		if line != "" {
			if first {
				first = false
				if strings.HasPrefix(line, "MODE ") {
					mode = strings.TrimSpace(strings.TrimPrefix(line, "MODE "))
					if mode != "tokens" && mode != "ast" && mode != "both" {
						fmt.Fprintf(os.Stderr, "frontdump: unknown mode %q\n", mode)
						os.Exit(2)
					}
					if err != nil {
						break
					}
					continue
				}
			}
			block, berr := frontdump.Block(mode, line)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "frontdump: %v\n", berr)
				status = 1
			} else {
				fmt.Print(block)
			}
		}
		if err != nil {
			break
		}
	}
	os.Exit(status)
}
