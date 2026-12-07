package mcpserver

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestSDKLoggerDemotesInfo(t *testing.T) {
	var b bytes.Buffer
	logger := sdkLogger(slog.New(slog.NewJSONHandler(&b, &slog.HandlerOptions{Level: slog.LevelInfo})))
	logger.Info("session connected")
	logger.With("k", "v").WithGroup("g").Warn("kept", "a", 1)
	out := b.String()
	if strings.Contains(out, "session connected") {
		t.Errorf("info record not demoted below the info threshold: %s", out)
	}
	if !strings.Contains(out, `"msg":"kept"`) || !strings.Contains(out, `"k":"v"`) || !strings.Contains(out, `"g":{"a":1}`) {
		t.Errorf("warn record lost or attributes dropped: %s", out)
	}

	b.Reset()
	sdkLogger(slog.New(slog.NewJSONHandler(&b, &slog.HandlerOptions{Level: slog.LevelDebug}))).Info("session connected")
	if !strings.Contains(b.String(), `"level":"DEBUG"`) {
		t.Errorf("demoted record missing at debug level: %s", b.String())
	}
}
