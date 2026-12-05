<div align="center">
  <br />
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/logo-light.svg" />
    <img src=".github/assets/logo-light.svg" alt="aletheia" width="64" height="64" />
  </picture>
  <h1>aletheia</h1>
  <p><strong>WhatsApp and Samsung call evidence for your local AI agents, over MCP.</strong></p>
  <p>One Go binary. Runs on your machine. Opt in one contact, sync calls and texts, verify claims.</p>
</div>

<p align="center">
  <a href="https://github.com/anandakrishnone/aletheia/blob/main/LICENSE"><picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/badge/license-MIT-181A1F?style=flat&labelColor=0B0C0F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/badge/license-MIT-101114?style=flat&labelColor=F4F5F7" /><img src="https://img.shields.io/badge/license-MIT-101114?style=flat&labelColor=F4F5F7" alt="MIT License" /></picture></a>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/badge/macOS%20·%20Linux%20·%20Windows-Pure%20Go-181A1F?style=flat&labelColor=0B0C0F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/badge/macOS%20·%20Linux%20·%20Windows-Pure%20Go-101114?style=flat&labelColor=F4F5F7" /><img src="https://img.shields.io/badge/macOS%20·%20Linux%20·%20Windows-Pure%20Go-101114?style=flat&labelColor=F4F5F7" alt="macOS, Linux, Windows, Pure Go" /></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/badge/MCP-9%20tools%20·%203%20prompts-181A1F?style=flat&labelColor=0B0C0F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/badge/MCP-9%20tools%20·%203%20prompts-101114?style=flat&labelColor=F4F5F7" /><img src="https://img.shields.io/badge/MCP-9%20tools%20·%203%20prompts-101114?style=flat&labelColor=F4F5F7" alt="MCP 9 tools, 3 prompts" /></picture>
  <a href="https://github.com/anandakrishnone/aletheia/stargazers"><picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/github/stars/anandakrishnone/aletheia?label=stars&style=flat&logo=github&logoColor=F7F8FA&labelColor=0B0C0F&color=181A1F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/github/stars/anandakrishnone/aletheia?label=stars&style=flat&logo=github&logoColor=101114&labelColor=F4F5F7&color=101114" /><img src="https://img.shields.io/github/stars/anandakrishnone/aletheia?label=stars&style=flat&logo=github&logoColor=101114&labelColor=F4F5F7&color=101114" alt="GitHub Stars" /></picture></a>
</p>

<p align="center">
  <a href="#install">Install</a> &nbsp;·&nbsp;
  <a href="#tools">Tools</a> &nbsp;·&nbsp;
  <a href="#agents">Agents</a> &nbsp;·&nbsp;
  <a href="#speed">Speed</a> &nbsp;·&nbsp;
  <a href="#how-it-works">Architecture</a> &nbsp;·&nbsp;
  <a href="#privacy--safety">Privacy</a> &nbsp;·&nbsp;
  <a href="#cli">CLI</a>
</p>

<br />

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/walkthrough-dark.gif" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/walkthrough-light.gif" />
    <img src=".github/assets/walkthrough-light.gif" alt="aletheia walkthrough" width="100%" />
  </picture>
</div>

<br />

`aletheia` (Greek: *unconcealed truth*) indexes explicitly opted-in WhatsApp chats and Samsung built-in call recordings into a local SQLite + FTS5 store, and exposes deterministic analytics and cited verification tools over MCP to Claude Code, Antigravity, Cursor, Codex, Windsurf, Zed, OpenCode, and 11 more local AI hosts.

No Docker, Node, cloud relays, or bulk contact scraping. Contacts you do not opt in never leave your phone or enter SQLite.

## Install

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/install-label-agent-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/install-label-agent-light.svg" />
    <img src=".github/assets/icons/install-label-agent-light.svg" alt="Ask your AI agent" width="151" height="24" />
  </picture>
</p>

```text
Install and connect https://github.com/anandakrishnone/aletheia
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/install-label-unix-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/install-label-unix-light.svg" />
    <img src=".github/assets/icons/install-label-unix-light.svg" alt="macOS &amp; Linux" width="179" height="24" />
  </picture>
</p>

```bash
curl -fsSL https://raw.githubusercontent.com/anandakrishnone/aletheia/main/install.sh | sh
~/.local/bin/aletheia connect --agent auto
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/install-label-windows-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/install-label-windows-light.svg" />
    <img src=".github/assets/icons/install-label-windows-light.svg" alt="Windows" width="115" height="24" />
  </picture>
</p>

```powershell
irm https://raw.githubusercontent.com/anandakrishnone/aletheia/main/install.ps1 | iex
aletheia connect --agent auto
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/install-label-sync-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/install-label-sync-light.svg" />
    <img src=".github/assets/icons/install-label-sync-light.svg" alt="Opt in &amp; sync" width="180" height="24" />
  </picture>
</p>

```bash
aletheia person add "Rahul Sharma" --wa-chat "Rahul Sharma" --call-match "Rahul Sharma,Rahul" --role "Co-founder"
aletheia sync whatsapp --person "Rahul Sharma"              # via local waconnect (or --file chat.zip)
aletheia sync calls --person "Rahul Sharma" --via adb       # pulls only Rahul's Samsung .m4a recordings
```

<details>
<summary>Automated agent setup protocol (<code>llms.txt</code> &amp; <code>SKILL.md</code>)</summary>

<br />

Machine-readable setup guides live in [`llms.txt`](llms.txt) and [`SKILL.md`](SKILL.md).

1. Run the platform installer above (or `./install.sh` from a local clone).
2. Run `~/.local/bin/aletheia connect --agent auto --json` (or `aletheia connect --agent auto --json` on Windows).
3. Opt in a contact in the terminal (`aletheia person add`), sync WhatsApp and Samsung calls, then inspect via `list_people`, `get_person_stats`, `call_vs_text_diff`, or `check_claim`.

</details>

<details>
<summary>Updating from an older version</summary>

<br />

Re-run the installer to overwrite the binary. Your `~/.aletheia/` directory (`aletheia.db`, locally pulled Samsung `.m4a` files, and exported dossiers) is preserved and migrated in place, so no re-enrollment or re-syncing is needed.

**macOS & Linux**

```bash
curl -fsSL https://raw.githubusercontent.com/anandakrishnone/aletheia/main/install.sh | sh
~/.local/bin/aletheia connect --agent auto
```

**Windows**

```powershell
irm https://raw.githubusercontent.com/anandakrishnone/aletheia/main/install.ps1 | iex
aletheia connect --agent auto
```

After updating the binary, reload MCP in your AI client so updated tool definitions load (in Antigravity reload MCP servers or start a new session, in Claude Code run `/mcp`, in Cursor toggle `aletheia` off and on in MCP settings, and in Claude Desktop, Zed, or Codex restart the app). Verify with `aletheia version` and `aletheia status`.

</details>

## Tools

9 consolidated tools (`~1,790` tokens total): `list_people` plus the 8 core analysis and verification tools below.

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools-grid-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/tools-grid-light.svg" />
    <img src=".github/assets/tools-grid-light.svg" alt="8 core aletheia MCP tools split into Read and Analyze (get_person_stats, get_timeline, search_evidence, call_vs_text_diff) and Context, Verify, and Export (set_person_context, check_claim, save_call_transcript, export_report)" width="100%" />
  </picture>
</div>

<br />

| MCP Primitive | Available |
| :--- | :--- |
| **Resources** | `aletheia://people` · `aletheia://person/{person}` |
| **Prompts** | `analyze-person` · `verify-claim` · `call-vs-text-diff` |

<details>
<summary>Pluggable call transcription backends (<code>agent-native</code>, <code>gemini</code>, <code>whisper</code>)</summary>

<br />

| Backend | How it works | Requirement |
| :--- | :--- | :--- |
| `agent-native` *(default)* | Leaves `.m4a` files 100% local; MCP tools return `audio_path` so multimodal agents transcribe and cache via `save_call_transcript` | None |
| `gemini` | Sends audio via Gemini REST API (`x-goog-api-key` header; inline under 15 MiB, resumable Files API above 15 MiB with immediate post-call file deletion) using a multilingual/code-mixed diarization prompt | `GEMINI_API_KEY` |
| `whisper` | Runs 100% offline via local `whisper-cli` (`whisper.cpp` + `ffmpeg` 16 kHz mono `.wav` conversion) or OpenAI `whisper` CLI | `whisper-cli` + `ffmpeg`, or `whisper` |

</details>

<details>
<summary>What's intentionally not included</summary>

<br />

- **Bulk contact ingestion.** Neither WhatsApp archives nor Samsung call folders are ever scanned into SQLite without an explicit `aletheia person add` entry.
- **MCP-initiated contact enrollment.** Adding or removing contacts stays CLI-only so prompt injection inside a chat cannot pull unselected contacts from your phone.
- **Clinical or psychological diagnoses.** All built-in prompts require cited timestamps, verbatim excerpts, and explicit reporting of untranscribed calls.
- **Writing to WhatsApp or modifying phone files.** Aletheia is strictly local read, indexing, and verification; ADB only lists and pulls matching audio files.

</details>

## Agents

<p align="center">Currently available to</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/agents-strip-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/agents-strip-light.svg" />
    <img src=".github/assets/agents-strip-light.svg" alt="18 supported AI agents: Claude Code, Antigravity, Cursor, Claude Desktop, Codex, Gemini CLI, VS Code, OpenClaw, Windsurf, OpenCode, Zed, Cline, Kiro, Trae, Roo Code, Amp, Goose, LM Studio" width="620" height="124" />
  </picture>
</p>

<p align="center">
  <b><code>aletheia connect --agent auto</code></b><br />
  detects and configures all 18 supported hosts automatically without touching your other MCP servers.
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/agents-note-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/agents-note-light.svg" />
    <img src=".github/assets/agents-note-light.svg" alt="Using another MCP client? Run aletheia connect --no-write --json to print a ready-to-paste config snippet." width="100%" />
  </picture>
</p>

## Speed

Measured on Apple M4 (`CGO_ENABLED=0`, 2,000 WhatsApp messages, 100 transcribed calls, 25 opted-in contacts).

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/benchmarks-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/benchmarks-light.svg" />
    <img src=".github/assets/benchmarks-light.svg" alt="aletheia benchmarks on Apple M4: ResolvePerson 73.6 ns, tools/list 0.28 ms, search_evidence 0.51 ms, get_timeline 0.52 ms, check_claim 0.96 ms, get_person_stats 2.36 ms" width="100%" />
  </picture>
</div>

## How It Works

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/architecture-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/architecture-light.svg" />
    <img src=".github/assets/architecture-light.svg" alt="aletheia local architecture" width="100%" />
  </picture>
</div>

<br />

WhatsApp chats (via `waconnect export -chat <name> -format json` or standard `.zip`/`.txt` exports) and Samsung built-in call recordings (`Call recording <Contact>_<YYMMDD>_<HHMMSS>.m4a` and legacy `Call_<Contact>_<YYMMDD>_<HHMMSS>.m4a` from `/sdcard/Recordings/Call/` and `/sdcard/Call/`) are filtered strictly against opted-in contacts and indexed into `~/.aletheia/aletheia.db` (`0600`). SQLite triggers maintain one unified `evidence_fts` FTS5 index in O(1) across both chats and call transcripts, served to local AI hosts over `aletheia serve` (`stdio`).

## Privacy & Safety

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/privacy-grid-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/privacy-grid-light.svg" />
    <img src=".github/assets/privacy-grid-light.svg" alt="aletheia privacy and safety guarantees: strict opt-in gate, selective ADB pull, local only storage, CLI-only enrollment, prompt isolation, and non-diagnostic prompts" width="100%" />
  </picture>
</div>

## CLI

**Setup & connect**

```bash
aletheia connect --agent auto               # Auto-detect and wire all installed AI hosts
aletheia connect --no-write --json          # Preview ready-to-paste MCP config snippets
aletheia status                             # Check local DB totals and installed helpers
aletheia version                            # Print installed binary version
aletheia serve                              # Run the MCP server over stdio
```

**Opt-in contacts**

```bash
aletheia person add "Rahul" --phone "+919876543210" --role "Vendor"  # Opt in a contact
aletheia person list                                                 # List contacts and counts
aletheia person remove "Rahul" --delete-audio                        # Purge DB rows and audio
```

**Selective sync**

```bash
aletheia sync whatsapp --person "Rahul"                              # Export via local waconnect
aletheia sync whatsapp --person "Rahul" --file ./chat.zip            # Import .zip, .txt, or .json
aletheia sync calls --person "Rahul" --via adb --dry-run             # Preview Samsung ADB matches
aletheia sync calls --person "Rahul" --folder ~/Recordings/Call      # Scan a local recordings dir
```

**Transcription, query & export**

```bash
aletheia transcribe --person "Rahul" --backend agent-native          # List pending .m4a paths
aletheia transcribe --person "Rahul" --backend gemini                # Gemini API (code-mixed speech)
aletheia transcribe --person "Rahul" --backend whisper               # Offline Whisper transcription
aletheia stats --person "Rahul"                                      # Deterministic stats in terminal
aletheia search --person "Rahul" "invoice"                           # Unified FTS5 search in terminal
aletheia export --person "Rahul" --format md                         # Write Markdown or JSON dossier
```

## Build from Source

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/build-label-go-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/build-label-go-light.svg" />
    <img src=".github/assets/icons/build-label-go-light.svg" alt="Pure Go, zero CGO" width="167" height="24" />
  </picture>
</p>

```bash
git clone https://github.com/anandakrishnone/aletheia.git && cd aletheia
CGO_ENABLED=0 go build -o ~/.local/bin/aletheia ./cmd/aletheia
CGO_ENABLED=0 go test ./...
```

Requires Go 1.26+ (see [`go.mod`](go.mod)), with no CGO or external system libraries.

<br />

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/footer-divider-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/footer-divider-light.svg" />
    <img src=".github/assets/footer-divider-light.svg" alt="" width="112" height="8" />
  </picture>
</div>

<br />

<p align="center">
  Built with <a href="https://github.com/modelcontextprotocol/go-sdk">go-sdk</a> and <a href="https://gitlab.com/cznic/sqlite">modernc.org/sqlite</a>.
</p>

<br />

<p align="center">
  <a href="https://github.com/anandakrishnone">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset=".github/assets/footer-pill-dark.svg" />
      <source media="(prefers-color-scheme: light)" srcset=".github/assets/footer-pill-light.svg" />
      <img src=".github/assets/footer-pill-light.svg" alt="anandakrishnone" width="176" height="40" />
    </picture>
  </a>
</p>
