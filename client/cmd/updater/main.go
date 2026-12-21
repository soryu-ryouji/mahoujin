package main

import (
	"fmt"
	"os"

	"mahoujin/client/internal/update"
)

func main() {
	if err := update.RunHelper(); err != nil {
		fmt.Fprintln(os.Stderr, "updater:", err)
		os.Exit(1)
	}
}
