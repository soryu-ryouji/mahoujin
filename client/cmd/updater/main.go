package main

import (
	"fmt"
	"os"

	"mahoujin/client/internal/update"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(update.Version)
		return
	}
	if err := update.RunHelper(); err != nil {
		fmt.Fprintln(os.Stderr, "updater:", err)
		os.Exit(1)
	}
}
