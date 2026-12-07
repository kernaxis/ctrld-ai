// Command ctrld-ai is an MCP server for Control D.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/kernaxis/ctrld-ai/internal/auth"
	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/httpserver"
	"github.com/kernaxis/ctrld-ai/internal/logging"
	"github.com/kernaxis/ctrld-ai/internal/mcpserver"
)

// Set at build time with -ldflags "-X main.version=... -X main.buildDate=...".
var (
	version   = "dev"
	buildDate = "unknown"
)

const (
	exitOK = iota
	exitRuntime
	exitUsage
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Environ(), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main without process globals, so it can be tested.
func run(ctx context.Context, args, environ []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ctrld-ai", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print the version and exit")
	probe := fs.Bool("healthcheck", false, "probe the readiness endpoint of a running server and exit 0 when it is ready")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: ctrld-ai [-version | -healthcheck]\n\nConfiguration is read from environment variables; see docs/configuration.md.")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return exitUsage
	}
	if *showVersion {
		_, _ = fmt.Fprintf(stdout, "ctrld-ai %s (built %s)\n", version, buildDate)
		return exitOK
	}
	if *probe {
		return healthcheck(ctx, environ, stderr)
	}

	cfg, warnings, err := config.Load(environ)
	if err != nil {
		// The logger depends on the configuration; report on stderr directly.
		// config.Load never puts secret values in its errors.
		_, _ = fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return exitUsage
	}

	logger := logging.New(stderr, cfg.LogFormat, cfg.LogLevel)
	for _, w := range warnings {
		logger.Warn("configuration warning", "detail", w)
	}
	logger.Info("starting ctrld-ai", "version", version, "build_date", buildDate, "config", cfg)

	authn, err := auth.Middleware(cfg, logger)
	if err != nil {
		logger.Error("cannot set up authentication", "error", err)
		return exitRuntime
	}
	cd, err := connectControlD(ctx, cfg, logger)
	if err != nil {
		logger.Error("cannot start", "error", err)
		return exitRuntime
	}
	mcpSrv := mcpserver.NewServer(cfg, mcpserver.BuildInfo{Version: version, BuildDate: buildDate}, cd.upstreams(), logger)

	srv := httpserver.New(cfg.ListenAddr(), logger, httpserver.NewProxyResolver(cfg.TrustedProxies))
	srv.Handle(cfg.MCPPath, mcpserver.NewHandler(mcpSrv, authn, logger))
	if err := srv.ListenAndServe(ctx); err != nil {
		logger.Error("server stopped with an error", "error", err)
		return exitRuntime
	}
	logger.Info("ctrld-ai stopped")
	return exitOK
}
