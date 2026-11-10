// Command semadump is stage-0's side of the semantic parity protocol.
//
// It reads the mode line and the file list from stdin and writes one block per
// file, exactly as cmd/frontdump does for the front end, so the Kova-written
// analyzer can be diffed against stage-0 byte for byte.
//
// Usage:
//
//	printf 'MODE ast\ntests/integration/test_undefined_name.kova\n' | ./semadump
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/kova/kova-compiler/pkg/semadump"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	first := true
	status := 0
	for {
		line, err := in.ReadString('\n')
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line != "" {
			if first {
				first = false
				if strings.HasPrefix(line, "MODE ") {
					if err != nil {
						break
					}
					continue
				}
			}
			block, berr := semadump.Block(line)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "semadump: %v\n", berr)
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
