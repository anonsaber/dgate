package main

import (
	"os"

	"dgate/internal/dgate"
)

func main() {
	os.Exit(dgate.Run(os.Args[1:], os.Stdout, os.Stderr))
}
