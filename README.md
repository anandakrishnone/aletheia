<div align="center">
  <br />
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/logo-light.svg" />
    <img src=".github/assets/logo-light.svg" alt="aletheia emblem" width="64" height="64" />
  </picture>
  <h1>aletheia</h1>
  <p><strong>Local-first WhatsApp and Samsung call evidence for your AI agents, over MCP.</strong></p>
  <p>One pure-Go binary. Strict opt-in indexing. Deterministic analytics and cited claim checks.</p>
</div>

<p align="center">
  <a href="https://github.com/anandakrishnone/aletheia/blob/main/LICENSE"><picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/badge/license-MIT-181A1F?style=flat&labelColor=0B0C0F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/badge/license-MIT-101114?style=flat&labelColor=F4F5F7" /><img src="https://img.shields.io/badge/license-MIT-101114?style=flat&labelColor=F4F5F7" alt="MIT License" /></picture></a>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/badge/Go-1.24%2B%20·%20Zero%20CGO-181A1F?style=flat&labelColor=0B0C0F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/badge/Go-1.24%2B%20·%20Zero%20CGO-101114?style=flat&labelColor=F4F5F7" /><img src="https://img.shields.io/badge/Go-1.24%2B%20·%20Zero%20CGO-101114?style=flat&labelColor=F4F5F7" alt="Go 1.24+, Zero CGO" /></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/badge/MCP-9%20tools%20·%203%20prompts-181A1F?style=flat&labelColor=0B0C0F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/badge/MCP-9%20tools%20·%203%20prompts-101114?style=flat&labelColor=F4F5F7" /><img src="https://img.shields.io/badge/MCP-9%20tools%20·%203%20prompts-101114?style=flat&labelColor=F4F5F7" alt="MCP 9 tools, 3 prompts" /></picture>
  <a href="https://github.com/anandakrishnone/aletheia/stargazers"><picture><source media="(prefers-color-scheme: dark)" srcset="https://img.shields.io/github/stars/anandakrishnone/aletheia?label=stars&style=flat&logo=github&logoColor=F7F8FA&labelColor=0B0C0F&color=181A1F" /><source media="(prefers-color-scheme: light)" srcset="https://img.shields.io/github/stars/anandakrishnone/aletheia?label=stars&style=flat&logo=github&logoColor=101114&labelColor=F4F5F7&color=101114" /><img src="https://img.shields.io/github/stars/anandakrishnone/aletheia?label=stars&style=flat&logo=github&logoColor=101114&labelColor=F4F5F7&color=101114" alt="GitHub Stars" /></picture></a>
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> &nbsp;·&nbsp;
  <a href="#tools">Tools</a> &nbsp;·&nbsp;
  <a href="#transcription">Transcription</a> &nbsp;·&nbsp;
  <a href="#how-it-works">Architecture</a> &nbsp;·&nbsp;
  <a href="#privacy--safety">Privacy</a> &nbsp;·&nbsp;
  <a href="#cli">CLI</a> &nbsp;·&nbsp;
  <a href="#build-from-source">Build</a>
</p>

<br />

`aletheia` (Greek: *unconcealed truth*) connects opt-in WhatsApp chats and Samsung built-in call recordings into a local SQLite + FTS5 index, then exposes deterministic analytics and cited verification tools over MCP `stdio`.

No cloud sync, Docker containers, or bulk archive scraping. Contacts you do not opt in are never pulled from your phone or written to SQLite.

## Quickstart

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/label-quickstart-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/label-quickstart-light.svg" />
    <img src=".github/assets/icons/label-quickstart-light.svg" alt="Opt in a contact" width="164" height="24" />
  </picture>
</p>

```bash
go install github.com/anandakrishnone/aletheia/cmd/aletheia@latest

aletheia person add "Rahul Sharma" \
  --wa-chat "Rahul Sharma" \
  --phone "+91 98765 43210" \
  --call-match "Rahul Sharma,Rahul" \
  --role "Co-founder" \
  --relationship "Business partner" \
  --notes "Verify timeline of invoice payments and vendor commitments"
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/label-whatsapp-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/label-whatsapp-light.svg" />
    <img src=".github/assets/icons/label-whatsapp-light.svg" alt="Sync WhatsApp chat" width="184" height="24" />
  </picture>
</p>

```bash
# Via local waconnect CLI (exports only the selected contact)
aletheia sync whatsapp --person "Rahul Sharma"

# Or from a standard WhatsApp mobile .zip or .txt export
aletheia sync whatsapp --person "Rahul Sharma" --file ~/Downloads/"WhatsApp Chat with Rahul Sharma.zip"
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/label-samsung-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/label-samsung-light.svg" />
    <img src=".github/assets/icons/label-samsung-light.svg" alt="Sync Samsung call recordings" width="242" height="24" />
  </picture>
</p>

```bash
# Preview matching recordings on your phone (/sdcard/Recordings/Call/ and /sdcard/Call/)
aletheia sync calls --person "Rahul Sharma" --via adb --dry-run

# Pull only matching recordings via ADB, or scan a local folder
aletheia sync calls --person "Rahul Sharma" --via adb
aletheia sync calls --person "Rahul Sharma" --folder ~/Recordings/Call
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/label-transcribe-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/label-transcribe-light.svg" />
    <img src=".github/assets/icons/label-transcribe-light.svg" alt="Transcribe recordings" width="188" height="24" />
  </picture>
</p>

```bash
aletheia transcribe --person "Rahul Sharma" --backend agent-native  # Default: expose local .m4a paths to multimodal agents
aletheia transcribe --person "Rahul Sharma" --backend gemini        # Optional: GEMINI_API_KEY (code-mixed speech)
aletheia transcribe --person "Rahul Sharma" --backend whisper       # Optional: local whisper-cli / whisper CLI
```

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/label-mcp-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/label-mcp-light.svg" />
    <img src=".github/assets/icons/label-mcp-light.svg" alt="Connect MCP client" width="178" height="24" />
  </picture>
</p>

```json
{
  "mcpServers": {
    "aletheia": {
      "command": "aletheia",
      "args": ["serve"]
    }
  }
}
```

<details>
<summary>Automated agent setup protocol (<code>llms.txt</code> &amp; <code>SKILL.md</code>)</summary>

<br />

Machine-readable setup and tool playbooks live in [`llms.txt`](llms.txt) and [`SKILL.md`](SKILL.md).

1. Run `aletheia status` to verify local `waconnect`, `adb`, `ffmpeg`, `ffprobe`, and `whisper` binaries.
2. Add a contact in the terminal with `aletheia person add`, sync WhatsApp and Samsung calls, then register `aletheia serve` as a `stdio` MCP server.
3. Call `list_people`, `set_person_context`, `get_person_stats`, `call_vs_text_diff`, or `check_claim` from chat.

</details>

## Tools

9 deterministic MCP tools, 3 evidence-backed prompts, and 2 resources over `stdio`.

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/tools-grid-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/tools-grid-light.svg" />
    <img src=".github/assets/tools-grid-light.svg" alt="9 aletheia MCP tools: list_people, set_person_context, get_person_stats, get_timeline, search_evidence, call_vs_text_diff, check_claim, save_call_transcript, export_report" width="100%" />
  </picture>
</div>

<br />

| MCP Primitive | Available |
| :--- | :--- |
| **Prompts** | `analyze-person` · `verify-claim` · `call-vs-text-diff` |
| **Resources** | `aletheia://people` · `aletheia://person/{person}` |

<details>
<summary>What's intentionally not included</summary>

<br />

- **Bulk contact ingestion.** Neither WhatsApp chats nor Samsung call folders are ever scanned into SQLite without an explicit `aletheia person add` entry.
- **MCP-initiated contact enrollment.** Adding or removing contacts stays CLI-only so prompt injection inside a chat cannot pull unselected contacts from your phone.
- **Psychological or clinical diagnosis.** Prompts enforce factual timelines, verbatim quotes, and explicit disclosure of untranscribed recordings.
- **Sending messages or modifying phone state.** Aletheia is strictly a local read, indexing, and analysis layer; ADB only lists and pulls matching audio files.

</details>

## Transcription

Call transcription is pluggable and cached in local SQLite + FTS5 once completed.

| Backend | Behavior | Requirements |
| :--- | :--- | :--- |
| `agent-native` *(default)* | Leaves audio 100% local; MCP tools return `audio_path` for pending `.m4a` calls so multimodal agents transcribe and cache via `save_call_transcript` | None |
| `gemini` | Sends audio directly via Gemini REST API (inline under 15 MiB, resumable Files API above 15 MiB) with a multilingual/code-mixed JSON diarization prompt | `GEMINI_API_KEY` |
| `whisper` | Runs 100% offline via local `whisper-cli` (`whisper.cpp`, auto-converting `.m4a` to 16 kHz mono `.wav` via `ffmpeg`) or OpenAI `whisper` CLI | `whisper-cli` + `ffmpeg`, or `whisper` |

## How It Works

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/architecture-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/architecture-light.svg" />
    <img src=".github/assets/architecture-light.svg" alt="aletheia local architecture: WhatsApp and Samsung Calls feed into aletheia core SQLite FTS5 engine, serving local stdio MCP hosts and Markdown or JSON dossiers" width="100%" />
  </picture>
</div>

<br />

WhatsApp chats (via `waconnect export -chat <name> -format json` or `.zip`/`.txt` exports) and Samsung call recordings (`Call recording <Contact>_<YYMMDD>_<HHMMSS>.m4a` and legacy `Call_<Contact>_<YYMMDD>_<HHMMSS>.m4a` from `/sdcard/Recordings/Call/` and `/sdcard/Call/`) are filtered strictly against opted-in contacts and indexed into `~/.aletheia/aletheia.db`. SQLite triggers maintain a single `evidence_fts` FTS5 table in O(1) across both messages and call transcripts, served to any local AI host over `aletheia serve` (`stdio`).

## Privacy & Safety

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/privacy-grid-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/privacy-grid-light.svg" />
    <img src=".github/assets/privacy-grid-light.svg" alt="aletheia privacy and safety guarantees: strict opt-in gate, selective ADB pull, local only storage, CLI-only enrollment, prompt isolation, non-diagnostic prompts" width="100%" />
  </picture>
</div>

## CLI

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

**Transcription, export & MCP**

```bash
aletheia transcribe --person "Rahul" --backend agent-native          # List pending .m4a paths
aletheia transcribe --person "Rahul" --backend whisper               # Offline Whisper transcription
aletheia export --person "Rahul" --format md                         # Write Markdown or JSON dossier
aletheia serve                                                       # Run MCP server over stdio
aletheia status                                                      # Show index and local tools
```

## Build from Source

<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/icons/label-go-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/icons/label-go-light.svg" />
    <img src=".github/assets/icons/label-go-light.svg" alt="Pure Go, zero CGO" width="167" height="24" />
  </picture>
</p>

```bash
git clone https://github.com/anandakrishnone/aletheia.git && cd aletheia
CGO_ENABLED=0 go build -o bin/aletheia ./cmd/aletheia
go test -race ./...
```

Requires Go 1.24+ (see [`go.mod`](go.mod)), with no CGO or external C libraries.

<br />

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/footer-divider-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/footer-divider-light.svg" />
    <img src=".github/assets/footer-divider-light.svg" alt="" width="112" height="8" />
  </picture>
  <br />
  <br />
  <p>Built with <a href="https://github.com/modelcontextprotocol/go-sdk">modelcontextprotocol/go-sdk</a> and <a href="https://gitlab.com/cznic/sqlite">modernc.org/sqlite</a> by <a href="https://github.com/anandakrishnone">@anandakrishnone</a>.</p>
</div>
