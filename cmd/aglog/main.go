// Command aglog writes log records and stage status for admingui tasks. See
// "aglog help" and TASK_CONTRACT.md §8.
package main

import (
	"fmt"
	"os"

	"github.com/jvzantvoort/admingui/internal/aglog"
)

var version = "dev" // set with -ldflags "-X main.version=..."

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("aglog", version)
		return
	}
	os.Exit(aglog.Main(os.Args[1:], aglog.EnvFromOS()))
}
