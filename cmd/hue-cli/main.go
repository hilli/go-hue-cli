// Command hue-cli controls Philips Hue bridges over the Hue API v2.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/hilli/go-hue-cli/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := cli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "hue-cli:", err)
		os.Exit(1)
	}
}
