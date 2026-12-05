package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// SupportedTargets lists all 18 local AI hosts that `aletheia connect --agent auto` can wire over stdio.
var SupportedTargets = []string{
	"claude-code", "claude-desktop", "cursor", "antigravity",
	"codex", "gemini-cli", "vscode", "openclaw",
	"windsurf", "opencode", "zed", "cline", "kiro",
	"trae", "roo-code", "amp", "goose", "lmstudio",
}

// TargetResult describes the configuration action for one AI host.
type TargetResult struct {
	Agent       string         `json:"agent"`
	Transport   string         `json:"transport"`
	ServerName  string         `json:"server_name"`
	ConfigPath  string         `json:"config_path,omitempty"`
	Applied     bool           `json:"applied"`
	ReloadHint  string         `json:"reload_hint,omitempty"`
	Error       string         `json:"error,omitempty"`
	StdioConfig map[string]any `json:"stdio_config"`
}

// DetectInstalled returns all supported MCP hosts detected on the local machine.
func DetectInstalled(home string) []string {
	var found []string
	add := func(name string) { found = append(found, name) }

	if dirExists(filepath.Join(home, ".gemini", "config")) || dirExists(filepath.Join(home, ".gemini", "antigravity")) {
		add("antigravity")
	}
	if _, err := exec.LookPath("claude"); err == nil || fileExists(filepath.Join(home, ".claude.json")) {
		add("claude-code")
	}
	if dirExists(filepath.Dir(claudeDesktopConfigPath(home))) {
		add("claude-desktop")
	}
	if dirExists(filepath.Join(home, ".cursor")) {
		add("cursor")
	}
	if _, err := exec.LookPath("codex"); err == nil || dirExists(filepath.Join(home, ".codex")) {
		add("codex")
	}
	if _, err := exec.LookPath("gemini"); err == nil || fileExists(filepath.Join(home, ".gemini", "settings.json")) {
		add("gemini-cli")
	}
	if dirExists(filepath.Dir(vscodeMCPConfigPath(home))) {
		add("vscode")
	}
	if _, err := exec.LookPath("openclaw"); err == nil || dirExists(filepath.Join(home, ".openclaw")) {
		add("openclaw")
	}
	if dirExists(filepath.Join(home, ".codeium", "windsurf")) {
		add("windsurf")
	}
	if _, err := exec.LookPath("opencode"); err == nil || dirExists(filepath.Join(home, ".config", "opencode")) {
		add("opencode")
	}
	if _, err := exec.LookPath("zed"); err == nil || dirExists(filepath.Dir(zedConfigPath(home))) {
		add("zed")
	}
	if clineInstalled(home) {
		add("cline")
	}
	if _, err := exec.LookPath("kiro"); err == nil || dirExists(filepath.Join(home, ".kiro")) {
		add("kiro")
	}
	if dirExists(filepath.Dir(traeMCPConfigPath(home))) {
		add("trae")
	}
	if dirExists(filepath.Dir(filepath.Dir(rooCodeMCPConfigPath(home)))) {
		add("roo-code")
	}
	if _, err := exec.LookPath("amp"); err == nil || dirExists(filepath.Join(home, ".config", "amp")) {
		add("amp")
	}
	if _, err := exec.LookPath("goose"); err == nil || dirExists(filepath.Dir(gooseConfigPath(home))) {
		add("goose")
	}
	if dirExists(filepath.Join(home, ".lmstudio")) {
		add("lmstudio")
	}
	if len(found) == 0 {
		found = append(found, "generic")
	}
	sort.Strings(found)
	return found
}

// ConfigureTarget writes (or previews when dryRun=true) the `aletheia serve` stdio MCP entry
// into the target host's config without touching other MCP servers.
func ConfigureTarget(target, home, exePath, explicitDir string, dryRun bool) TargetResult {
	target = normalizeTarget(target)
	serverName := "aletheia"

	stdioArgs := []string{"serve"}
	if strings.TrimSpace(explicitDir) != "" {
		stdioArgs = append(stdioArgs, "--dir", explicitDir)
	}
	stdioSnippet := map[string]any{
		"command": exePath,
		"args":    stdioArgs,
	}
	res := TargetResult{
		Agent:       target,
		Transport:   "stdio",
		ServerName:  serverName,
		StdioConfig: stdioSnippet,
	}

	applyJSON := func(path, rootKey string, entry map[string]any, hint string) {
		res.ConfigPath = path
		res.ReloadHint = hint
		res.StdioConfig = entry
		if !dryRun {
			if err := upsertJSON(path, rootKey, serverName, entry); err != nil {
				res.Error = err.Error()
			} else {
				res.Applied = true
			}
		}
	}

	switch target {
	case "claude-code":
		applyJSON(filepath.Join(home, ".claude.json"), "mcpServers", stdioSnippet, "Open a new Claude Code session (or run /mcp).")
	case "claude-desktop":
		applyJSON(claudeDesktopConfigPath(home), "mcpServers", stdioSnippet, "Restart Claude Desktop to load aletheia.")
	case "cursor":
		applyJSON(filepath.Join(home, ".cursor", "mcp.json"), "mcpServers", stdioSnippet, "Cursor auto-reloads ~/.cursor/mcp.json.")
	case "antigravity":
		applyJSON(antigravityMCPConfigPath(home), "mcpServers", stdioSnippet, "Reload MCP servers in Antigravity.")
	case "gemini-cli":
		applyJSON(filepath.Join(home, ".gemini", "settings.json"), "mcpServers", stdioSnippet, "Start a new Gemini CLI session (or run /mcp).")
	case "vscode":
		vsEntry := map[string]any{"type": "stdio", "command": exePath, "args": stdioArgs}
		applyJSON(vscodeMCPConfigPath(home), "servers", vsEntry, "Open VS Code Copilot Chat -> MCP Servers and start aletheia.")
	case "codex":
		res.ConfigPath = filepath.Join(home, ".codex", "config.toml")
		res.ReloadHint = "Start a new Codex session."
		if !dryRun {
			if err := upsertCodexTOML(res.ConfigPath, serverName, exePath, stdioArgs); err != nil {
				res.Error = err.Error()
			} else {
				res.Applied = true
			}
		}
	case "openclaw":
		applyJSON(filepath.Join(home, ".openclaw", "mcp.json"), "mcpServers", stdioSnippet, "Reload OpenClaw MCP configuration.")
	case "windsurf":
		applyJSON(filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"), "mcpServers", stdioSnippet, "Refresh MCP servers in Windsurf Cascade.")
	case "opencode":
		ocCmd := append([]string{exePath}, stdioArgs...)
		ocEntry := map[string]any{"type": "local", "command": ocCmd, "enabled": true}
		applyJSON(filepath.Join(home, ".config", "opencode", "opencode.json"), "mcp", ocEntry, "Start a new OpenCode session.")
	case "zed":
		applyJSON(zedConfigPath(home), "context_servers", stdioSnippet, "Restart Zed or reload context servers in Assistant.")
	case "cline":
		entry := map[string]any{"command": exePath, "args": stdioArgs, "disabled": false}
		applyJSON(clineMCPConfigPath(home), "mcpServers", entry, "Reload MCP Servers in Cline.")
	case "kiro":
		applyJSON(filepath.Join(home, ".kiro", "settings", "mcp.json"), "mcpServers", stdioSnippet, "Reconnect MCP servers in Kiro.")
	case "trae":
		applyJSON(traeMCPConfigPath(home), "mcpServers", stdioSnippet, "Reload MCP servers in Trae.")
	case "roo-code":
		entry := map[string]any{"command": exePath, "args": stdioArgs, "disabled": false}
		applyJSON(rooCodeMCPConfigPath(home), "mcpServers", entry, "Reload MCP Servers in Roo Code.")
	case "amp":
		applyJSON(filepath.Join(home, ".config", "amp", "settings.json"), "amp.mcpServers", stdioSnippet, "Start a new Amp session.")
	case "goose":
		res.ConfigPath = gooseConfigPath(home)
		res.ReloadHint = "Start a new Goose session."
		if !dryRun {
			if err := upsertGooseYAML(res.ConfigPath, serverName, exePath, stdioArgs); err != nil {
				res.Error = err.Error()
			} else {
				res.Applied = true
			}
		}
	case "lmstudio":
		applyJSON(filepath.Join(home, ".lmstudio", "mcp.json"), "mcpServers", stdioSnippet, "Reload MCP servers in LM Studio.")
	default:
		res.ReloadHint = "Add stdio_config under mcpServers.aletheia in your MCP client config."
	}
	return res
}

func normalizeTarget(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "claude", "claudecode", "claude_code":
		return "claude-code"
	case "claudedesktop", "claude_desktop":
		return "claude-desktop"
	case "gemini", "geminicli", "gemini_cli":
		return "gemini-cli"
	case "vs-code", "copilot":
		return "vscode"
	case "agy":
		return "antigravity"
	case "codeium":
		return "windsurf"
	case "open-code", "open_code":
		return "opencode"
	case "zed-editor":
		return "zed"
	case "claude-dev":
		return "cline"
	case "aws-kiro":
		return "kiro"
	case "trae-ide":
		return "trae"
	case "roo", "roocode", "roo_code":
		return "roo-code"
	case "ampcode", "sourcegraph-amp":
		return "amp"
	case "block-goose":
		return "goose"
	case "lm-studio", "lm_studio":
		return "lmstudio"
	case "":
		return "generic"
	default:
		return strings.ToLower(strings.TrimSpace(t))
	}
}

func antigravityMCPConfigPath(home string) string {
	v2Path := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if fileExists(v2Path) || dirExists(filepath.Join(home, ".gemini", "config")) {
		return v2Path
	}
	legacyPath := filepath.Join(home, ".gemini", "antigravity", "mcp_config.json")
	if fileExists(legacyPath) {
		return legacyPath
	}
	return v2Path
}

func claudeDesktopConfigPath(home string) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Claude", "claude_desktop_config.json")
		}
		return filepath.Join(home, "AppData", "Roaming", "Claude", "claude_desktop_config.json")
	default:
		return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
	}
}

func vscodeUserDir(home string) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Code", "User")
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Code", "User")
		}
		return filepath.Join(home, "AppData", "Roaming", "Code", "User")
	default:
		return filepath.Join(home, ".config", "Code", "User")
	}
}

func vscodeMCPConfigPath(home string) string { return filepath.Join(vscodeUserDir(home), "mcp.json") }

func zedConfigPath(home string) string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Zed", "settings.json")
		}
		return filepath.Join(home, "AppData", "Roaming", "Zed", "settings.json")
	}
	return filepath.Join(home, ".config", "zed", "settings.json")
}

func clineInstalled(home string) bool {
	if dirExists(filepath.Join(home, ".cline", "data")) {
		return true
	}
	return dirExists(filepath.Join(vscodeUserDir(home), "globalStorage", "saoudrizwan.claude-dev"))
}

func clineMCPConfigPath(home string) string {
	vscodePath := filepath.Join(vscodeUserDir(home), "globalStorage", "saoudrizwan.claude-dev", "settings", "cline_mcp_settings.json")
	if fileExists(vscodePath) || dirExists(filepath.Dir(filepath.Dir(vscodePath))) {
		return vscodePath
	}
	return filepath.Join(home, ".cline", "data", "settings", "cline_mcp_settings.json")
}

func rooCodeMCPConfigPath(home string) string {
	return filepath.Join(vscodeUserDir(home), "globalStorage", "rooveterinaryinc.roo-cline", "settings", "mcp_settings.json")
}

func traeMCPConfigPath(home string) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Trae", "User", "mcp.json")
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Trae", "User", "mcp.json")
		}
		return filepath.Join(home, "AppData", "Roaming", "Trae", "User", "mcp.json")
	default:
		return filepath.Join(home, ".config", "Trae", "User", "mcp.json")
	}
}

func gooseConfigPath(home string) string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "Block", "goose", "config", "config.yaml")
		}
		return filepath.Join(home, "AppData", "Roaming", "Block", "goose", "config", "config.yaml")
	}
	return filepath.Join(home, ".config", "goose", "config.yaml")
}

func upsertJSON(path, rootKey, name string, entry map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	doc := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		raw = bytes.TrimSpace(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &doc); err != nil {
				return fmt.Errorf("invalid JSON in %s: %w", path, err)
			}
		}
	}
	servers, _ := doc[rootKey].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers[name] = entry
	doc[rootKey] = servers
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(path, append(out, '\n'), 0o600)
}

func upsertCodexTOML(path, serverName, exePath string, args []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = fmt.Sprintf("%q", a)
	}
	beginMarker := "# BEGIN aletheia"
	endMarker := "# END aletheia"
	block := fmt.Sprintf("%s\n[mcp_servers.%s]\ncommand = %q\nargs = [%s]\n%s\n",
		beginMarker, serverName, exePath, strings.Join(quoted, ", "), endMarker)

	existing := ""
	if raw, err := os.ReadFile(path); err == nil {
		existing = string(raw)
	}
	if start := strings.Index(existing, beginMarker); start != -1 {
		if end := strings.Index(existing[start:], endMarker); end != -1 {
			endIdx := start + end + len(endMarker)
			if endIdx < len(existing) && existing[endIdx] == '\n' {
				endIdx++
			}
			return atomicWriteFile(path, []byte(existing[:start]+block+existing[endIdx:]), 0o600)
		}
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	if existing != "" {
		existing += "\n"
	}
	return atomicWriteFile(path, []byte(existing+block), 0o600)
}

func upsertGooseYAML(path, serverName, exePath string, args []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var argsYAML strings.Builder
	for _, a := range args {
		fmt.Fprintf(&argsYAML, "      - %q\n", a)
	}
	beginMarker := "  # BEGIN aletheia"
	endMarker := "  # END aletheia"
	block := fmt.Sprintf(
		"%s\n  %s:\n    name: %s\n    type: stdio\n    cmd: %q\n    args:\n%s    enabled: true\n    timeout: 300\n%s\n",
		beginMarker, serverName, serverName, exePath, argsYAML.String(), endMarker,
	)

	existing := ""
	if raw, err := os.ReadFile(path); err == nil {
		existing = string(raw)
	}
	if start := strings.Index(existing, beginMarker); start != -1 {
		if end := strings.Index(existing[start:], endMarker); end != -1 {
			endIdx := start + end + len(endMarker)
			if endIdx < len(existing) && existing[endIdx] == '\n' {
				endIdx++
			}
			return atomicWriteFile(path, []byte(existing[:start]+block+existing[endIdx:]), 0o600)
		}
	}
	if idx := findYAMLTopKey(existing, "extensions:"); idx != -1 {
		lineEnd := strings.IndexByte(existing[idx:], '\n')
		if lineEnd == -1 {
			return atomicWriteFile(path, []byte(existing+"\n"+block), 0o600)
		}
		insertAt := idx + lineEnd + 1
		return atomicWriteFile(path, []byte(existing[:insertAt]+block+existing[insertAt:]), 0o600)
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	if existing != "" {
		existing += "\n"
	}
	return atomicWriteFile(path, []byte(existing+"extensions:\n"+block), 0o600)
}

func findYAMLTopKey(doc, key string) int {
	offset := 0
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(line, key) {
			return offset
		}
		offset += len(line) + 1
	}
	return -1
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".aletheia-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func fileExists(p string) bool {
	i, err := os.Stat(p)
	return err == nil && !i.IsDir()
}

func dirExists(p string) bool {
	i, err := os.Stat(p)
	return err == nil && i.IsDir()
}
