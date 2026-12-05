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

func TestDetectInstalledAliasesBOMAndEdgeCases(t *testing.T) {
	// Isolate PATH so DetectInstalled checks only temp home directories deterministically.
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()

	// Empty home falls back to generic.
	if got := DetectInstalled(home); len(got) != 1 || got[0] != "generic" {
		t.Fatalf("expected [generic] for empty home, got %v", got)
	}

	// Create config dirs for a representative set of hosts including legacy antigravity & cline.
	dirs := []string{
		filepath.Join(home, ".gemini", "antigravity"),
		filepath.Join(home, ".cursor"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".codeium", "windsurf"),
		filepath.Join(home, ".openclaw"),
		filepath.Join(home, ".config", "opencode"),
		filepath.Join(home, ".kiro"),
		filepath.Join(home, ".config", "amp"),
		filepath.Join(home, ".lmstudio"),
		filepath.Join(home, ".cline", "data"),
		filepath.Dir(claudeDesktopConfigPath(home)),
		filepath.Dir(vscodeMCPConfigPath(home)),
		filepath.Dir(zedConfigPath(home)),
		filepath.Dir(traeMCPConfigPath(home)),
		filepath.Dir(filepath.Dir(rooCodeMCPConfigPath(home))),
		filepath.Dir(gooseConfigPath(home)),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".gemini", "settings.json"), []byte("{}"), 0o600)

	detected := DetectInstalled(home)
	if len(detected) != len(SupportedTargets) {
		t.Fatalf("expected all %d targets detected, got %d: %v", len(SupportedTargets), len(detected), detected)
	}

	// Alias normalization check.
	aliases := map[string]string{
		"claude": "claude-code", "claudedesktop": "claude-desktop", "gemini": "gemini-cli",
		"vs-code": "vscode", "agy": "antigravity", "codeium": "windsurf",
		"open-code": "opencode", "zed-editor": "zed", "claude-dev": "cline",
		"aws-kiro": "kiro", "trae-ide": "trae", "roo": "roo-code",
		"ampcode": "amp", "block-goose": "goose", "lm-studio": "lmstudio", "": "generic",
	}
	for in, want := range aliases {
		if got := normalizeTarget(in); got != want {
			t.Errorf("normalizeTarget(%q) = %q, want %q", in, got, want)
		}
	}

	// Dry-run + explicit data dir + unknown generic target.
	dry := ConfigureTarget("agy", home, "/bin/aletheia", "/custom/data", true)
	if dry.Applied || dry.Agent != "antigravity" || dry.Error != "" {
		t.Fatalf("unexpected dry-run result: %+v", dry)
	}
	gen := ConfigureTarget("unknown-host", home, "/bin/aletheia", "", false)
	if gen.Applied || gen.ConfigPath != "" || gen.ReloadHint == "" {
		t.Fatalf("unexpected generic result: %+v", gen)
	}

	// UTF-8 BOM in existing JSON config is stripped cleanly without error.
	bomCursor := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.WriteFile(bomCursor, append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"mcpServers":{"prev":{"command":"x"}}}`)...), 0o600); err != nil {
		t.Fatal(err)
	}
	resBOM := ConfigureTarget("cursor", home, "/bin/aletheia", "", false)
	if resBOM.Error != "" || !resBOM.Applied {
		t.Fatalf("UTF-8 BOM cursor config failed: %+v", resBOM)
	}

	// Invalid JSON returns clean error without crashing.
	_ = os.WriteFile(bomCursor, []byte("{not-json"), 0o600)
	if resBad := ConfigureTarget("cursor", home, "/bin/aletheia", "", false); resBad.Error == "" {
		t.Fatalf("expected invalid JSON error")
	}

	// Goose YAML insertion under existing `extensions:` key.
	gooseCfg := gooseConfigPath(home)
	_ = os.WriteFile(gooseCfg, []byte("GOOSE_MODEL: gpt-4o\nextensions:\n  existing:\n    enabled: true\n"), 0o600)
	if resG := ConfigureTarget("goose", home, "/bin/aletheia", "/data", false); resG.Error != "" || !resG.Applied {
		t.Fatalf("goose existing extensions insert failed: %+v", resG)
	}
	gRaw, _ := os.ReadFile(gooseCfg)
	if !strings.Contains(string(gRaw), "existing:") || !strings.Contains(string(gRaw), "aletheia:") {
		t.Fatalf("goose YAML missing existing or aletheia entry:\n%s", string(gRaw))
	}
}
