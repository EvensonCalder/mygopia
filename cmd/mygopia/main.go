// @scope.file cmd.main
// @hash sha256:395d9733722a55dc
// @implements spec.architecture sha256:4ebf85bc431921b3
// @ref default app.core sha256:aa7838312eea0d1a
// @ref default cli.runner sha256:ab3ac3c8862786c9
// Single-binary entrypoint dispatching no-arg invocations to the desktop GUI and subcommands to CLI/MCP.

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"mygopia/internal/app"
	"mygopia/internal/cli"
)

func main() {
	// Filter macOS LaunchServices -psn_* process serial arguments so launching Mygopia.app
	// from Finder/Spotlight always opens the desktop GUI.
	args := make([]string, 0, max(0, len(os.Args)-1))
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		args = append(args, a)
	}

	if len(args) > 0 {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		os.Exit(cli.Run(ctx, args, cli.Options{
			Version: app.AppVersion,
		}))
	}

	if err := app.RunDesktop(); err != nil {
		log.Fatal(err)
	}
}
