package main

import (
	"os"

	"github.com/kern/dongxi/cmd"
)

// exit ends the process. Tests replace this.
var exit = os.Exit

func main() {
	exit(cmd.Execute())
}
