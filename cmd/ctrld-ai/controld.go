package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/kernaxis/ctrld-ai/internal/config"
	"github.com/kernaxis/ctrld-ai/internal/controld/analytics"
	"github.com/kernaxis/ctrld-ai/internal/controld/dohverdict"
	"github.com/kernaxis/ctrld-ai/internal/controld/management"
	"github.com/kernaxis/ctrld-ai/internal/controld/upstream"
	"github.com/kernaxis/ctrld-ai/internal/mcpserver"
	"github.com/kernaxis/ctrld-ai/internal/tools"
)

// startupCheckTimeout bounds each upstream call made before serving.
const startupCheckTimeout = 10 * time.Second

// upstreamTransport replaces the network for every Control D client. Tests
// set it; production leaves it nil. The upstream base URLs stay fixed.
var upstreamTransport http.RoundTripper

// controlD holds the upstream clients. Writer, Destructive, Analytics and
// DoH are nil when the matching feature is disabled.
type controlD struct {
	Reader      *management.Reader
	Writer      *management.Writer
	Destructive *management.Destructive
	Analytics   *analytics.Client
	DoH         *dohverdict.Client
	logger      *slog.Logger
}

// errRejectedToken marks a Control D token the API refused at startup.
var errRejectedToken = errors.New("API token rejected by Control D")

// connectControlD builds the upstream clients and checks the API tokens.
// A token refused with 401 or 403 is fatal; any other failure (network,
// outage) is logged and startup continues, so a Control D incident does not
// keep the server down.
func connectControlD(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*controlD, error) {
	userAgent := "ctrld-ai/" + version
	mopts := management.Options{UserAgent: userAgent, Logger: logger, Transport: upstreamTransport}

	if err := verifyToken(ctx, "read", cfg.ReadToken, mopts, logger); err != nil {
		return nil, err
	}
	reader, err := management.NewReader(cfg.ReadToken, mopts)
	if err != nil {
		return nil, err
	}
	c := &controlD{Reader: reader, logger: logger}

	if cfg.WriteEnabled {
		if err := verifyToken(ctx, "write", cfg.WriteToken, mopts, logger); err != nil {
			return nil, err
		}
		if c.Writer, err = management.NewWriter(cfg, mopts); err != nil {
			return nil, err
		}
		if cfg.DestructiveEnabled {
			if c.Destructive, err = management.NewDestructive(cfg, c.Writer); err != nil {
				return nil, err
			}
		}
	}

	if cfg.AnalyticsEnabled {
		c.Analytics, err = analytics.New(cfg.ReadToken, reader, analytics.Options{
			HostOverride: cfg.AnalyticsHost, UserAgent: userAgent, Logger: logger, Transport: upstreamTransport,
		})
		if err != nil {
			return nil, err
		}
		dctx, cancel := context.WithTimeout(ctx, startupCheckTimeout)
		host, err := c.Analytics.Discover(dctx)
		cancel()
		if err != nil {
			// Analytics tools stay registered and report the failure;
			// discovery is retried on use.
			logger.Warn("analytics host discovery failed; analytics tools will report errors until it succeeds", "error", err)
		} else {
			logger.Info("analytics host resolved", "host", host)
		}
	}

	if cfg.DoHVerdictEnabled {
		if c.DoH, err = dohverdict.New(dohverdict.Options{UserAgent: userAgent, Logger: logger, Transport: upstreamTransport}); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func verifyToken(ctx context.Context, which string, token config.Secret, o management.Options, logger *slog.Logger) error {
	vctx, cancel := context.WithTimeout(ctx, startupCheckTimeout)
	defer cancel()
	err := management.VerifyToken(vctx, token, o)
	switch {
	case err == nil:
		logger.Info("Control D token accepted", "token", which)
		return nil
	case errors.Is(err, upstream.ErrUnauthorized), errors.Is(err, upstream.ErrForbidden):
		logger.Error("Control D rejected the API token", "token", which, "error", err)
		return errRejectedToken
	default:
		logger.Warn("cannot verify the Control D token; continuing", "token", which, "error", err)
		return nil
	}
}

// upstreams exposes the clients to the MCP server.
func (c *controlD) upstreams() mcpserver.Upstreams {
	h := map[string]func() upstream.HealthSnapshot{"management": c.Reader.Health}
	if c.Writer != nil {
		h["management_write"] = c.Writer.Health
	}
	if c.Analytics != nil {
		h["analytics"] = c.Analytics.Health
	}
	if c.DoH != nil {
		h["doh_verdict"] = c.DoH.Health
	}
	// Assign only non-nil clients: a nil pointer in an interface is not nil.
	src := tools.Sources{Logger: c.logger}
	if c.Writer != nil {
		src.Writer = c.Writer
	}
	if c.Destructive != nil {
		src.Destructive = c.Destructive
	}
	if c.Analytics != nil {
		src.Analytics = c.Analytics
	}
	if c.DoH != nil {
		src.Verdicts = c.DoH
	}
	return mcpserver.Upstreams{Tools: tools.New(c.Reader, src), Health: h}
}
