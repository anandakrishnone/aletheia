package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigureTargetsPreservesOtherServers(t *testing.T) {
	home := t.TempDir()

	// Seed an existing MCP config for cursor so we verify existing entries stay untouched.
	cursorDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(cursorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cursorCfg := filepath.Join(cursorDir, "mcp.json")
	if err := os.WriteFile(cursorCfg, []byte(`{"mcpServers":{"other":{"command":"foo"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Test every supported target in isolated temp home.
	for _, target := range SupportedTargets {
		res := ConfigureTarget(target, home, "/usr/local/bin/aletheia", "", false)
		if res.Error != "" || !res.Applied {
			t.Fatalf("target %s failed: %+v", target, res)
		}
		if res.ConfigPath == "" {
			t.Fatalf("target %s missing ConfigPath", target)
		}
	}

	// Verify cursor kept "other" AND added "aletheia".
	raw, err := os.ReadFile(cursorCfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["mcpServers"]["other"]; !ok {
		t.Fatalf("existing server entry was clobbered: %s", string(raw))
	}
	if _, ok := doc["mcpServers"]["aletheia"]; !ok {
		t.Fatalf("aletheia entry missing: %s", string(raw))
	}

	// Verify Codex TOML and Goose YAML idempotency.
	resCodex := ConfigureTarget("codex", home, "/usr/local/bin/aletheia", "", false)
	codexRaw, _ := os.ReadFile(resCodex.ConfigPath)
	if strings.Count(string(codexRaw), "# BEGIN aletheia") != 1 {
		t.Fatalf("codex block duplicated:\n%s", string(codexRaw))
	}
	resGoose := ConfigureTarget("goose", home, "/usr/local/bin/aletheia", "", false)
	gooseRaw, _ := os.ReadFile(resGoose.ConfigPath)
	if strings.Count(string(gooseRaw), "# BEGIN aletheia") != 1 {
		t.Fatalf("goose block duplicated:\n%s", string(gooseRaw))
	}
}
