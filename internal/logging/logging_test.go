package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/kernaxis/ctrld-ai/internal/config"
)

func TestNewJSON(t *testing.T) {
	var b bytes.Buffer
	logger := New(&b, config.LogFormatJSON, slog.LevelInfo)
	logger.Debug("hidden")
	logger.Info("shown", "k", "v")

	var rec map[string]any
	if err := json.Unmarshal(b.Bytes(), &rec); err != nil {
		t.Fatalf("output is not a single JSON record: %v\n%s", err, b.String())
	}
	if rec["msg"] != "shown" || rec["k"] != "v" {
		t.Errorf("record = %v", rec)
	}
}

func TestNewText(t *testing.T) {
	var b bytes.Buffer
	New(&b, config.LogFormatText, slog.LevelDebug).Debug("shown", "k", "v")
	if !strings.Contains(b.String(), "msg=shown") || !strings.Contains(b.String(), "k=v") {
		t.Errorf("output = %q", b.String())
	}
}
