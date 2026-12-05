# Chit Search, Enrichment & Auto-Labeling Plan

> Status: Planning / Architecture RFC  
> Scope: Backend search engine, multimodal media enrichment, `Sensitive` data protection, and Jev agent integration.

---

## 1. Established Goals

1. **Rich Multimodal Search** — Find notes not just by title and body, but by:
   * **Open Graph / URL metadata** (titles, descriptions, site names, YouTube metadata from pasted links).
   * **Text inside images & drawings (OCR)** (receipts, whiteboards, screenshots, handwritten notes).
   * **Visual themes & scenes** in photos and videos (*"cat on the kitchen counter"*, *"blue paint swatches"*).
   * **Spoken audio transcription** from videos and voice clips.
   * **Semantic meaning** (*"vet bill for the dog"* matching *"Happy Paws Clinic — $185"*).
2. **Server-First Search with Degraded Offline Fallback** — Rich search (OCR, transcripts, OG links, semantic vectors) runs exclusively on `chit-server`; clients do not sync bulky enriched payloads. When offline, the app falls back to its existing local search (`app/lib/ui/shelf.dart` over title, body, items, and labels) with a clear degraded-mode indicator. Similarly, when the server degrades (e.g., embeddings unavailable → lexical-only), the API explicitly signals `degraded: true` and why.
3. **Automatic Labeling & Taxonomy Evolution (Jev)** — Automatically assign a user's existing per-user `labels` to notes, and have **Jev** recognize emerging clusters of unlabeled notes to propose new labels when appropriate.
4. **Default `Sensitive` Safeguard** — A built-in `Sensitive` label/protection mechanism that keeps passwords, PINs, API keys, recovery codes, and financial/ID photos out of search indexes and cloud AI providers — acknowledging that users will inevitably store credentials in a notes app even though it isn't a password manager.
5. **Explore Cutting-Edge Backend Tech** — Treat this subsystem as an opportunity to build with modern 2025–2026 retrieval, multimodal AI, and agent-protocol primitives while preserving Chit's clean single-binary Go + PocketBase footprint.

### Environment & Constraints
* **Host:** Hostinger VPS KVM 4 (4 vCPU, 16 GB RAM, NVMe, **no GPU**).
* **Scale:** Several thousand notes (2,000–10,000+), ≤10 household users per instance.
* **Runtime:** Single static Go binary (`CGO_ENABLED=0` in `Dockerfile`), PocketBase on `modernc.org/sqlite` (`v1.60.1`), plus `ffmpeg` already installed in the container image.
* **Privacy:** No external database servers or heavy third-party SaaS; outbound AI calls go through **OpenRouter** with zero-data-retention routing (`"data_collection": "deny"`).

---

## 2. Recommended Cutting-Edge Tech Stack

Rather than bolting on heavy sidecar services (Meilisearch, Qdrant, Redis, Python workers), we can build a genuinely modern AI retrieval stack **entirely inside Chit's single Go binary and SQLite database**:

| Layer | Recommended Tech | Why It's Exciting & Right for Chit |
| :--- | :--- | :--- |
| **Hybrid Search** | **SQLite FTS5** + **`modernc.org/sqlite/vec`** (`vec0`) + **Reciprocal Rank Fusion (RRF)** | `modernc.org/sqlite` (v1.47+) ships **pure-Go `sqlite-vec` built in** — already in Chit's `go.mod` (`v1.60.1`). Zero CGO, zero external vector DB. Measured in a spike against PocketBase's own connection settings: a nearest-neighbor query over 10,000 vectors of 1,536 floats takes about 26 ms on the dev box, with no index beyond the table itself. |
| **Multimodal Extraction** | **OpenRouter Vision/Audio LLMs** (`google/gemini-2.5-flash-lite` / `google/gemini-3.1-flash-lite`) + **Structured Outputs** | Single API call per media item returns structured JSON (`ocr`, `caption`, `transcript`, `contains_sensitive_data`). `ffmpeg` downsamples videos before upload (1 fps / 720p + audio) to keep tokens tiny. |
| **Embeddings** | **OpenRouter `/v1/embeddings`** (`openai/text-embedding-3-small`) — *with a clean seam for `google/gemini-embedding-2`* | Same OpenRouter key, $0.02/M tokens (pennies for 5k notes). `google/gemini-embedding-2` is now also directly on OpenRouter, so a pluggable `Embedder` interface lets us benchmark native multimodal embeddings later with zero new vendors. |
| **Durable Queue & Lineage** | **Plain SQLite table `chit_jobs`** + **`video.go`-style backfill feeder** + **Content-Hash Lineage** | Steals the **CocoIndex** incremental lineage model ($\text{Target} = F(\text{Source})$): independent hashes per attachment/link/note ensure edits only re-run what actually changed, with atomic `UPSERT` debounce inside PocketBase's single DB pool. |
| **Label Suggestions** | **Jev** (`typesafe/jev-1.13`) through **OpenRouter's Decisions API**, as agreed in `design.md` | Jev is a decision model: the server sends it a state and typed questions, and it answers each with a probability in about 0.2 s for about $0.00002 a call. It scores a note against each existing label in one call. It writes no text and calls no tools. |
| **Label Examples** | **Nearest labeled notes from `vec0`** | Karakeep's trick, fitted to Jev: for each label, the state carries the titles of the already-labeled notes nearest to this one, so a bare name like "Home" has meaning and similar notes get the same label. |
| **New Label Names** | **A cheap generative model** (Claude Haiku 5.5 or Gemini Flash-Lite) | Only when no existing label fits. It is given the existing labels so it doesn't coin "Shopping" beside "Groceries". |
| **Agent Access (optional, later)** | **Official Go MCP SDK (`modelcontextprotocol/go-sdk`)** | A separate item for general agents such as Claude Code: search and read notes over MCP. Not how Jev is reached. |

---

## 3. End-to-End Architecture

```mermaid
flowchart TD
    Edit["Note Edit / Attachment Upload / Editor Close (presence.go)"] --> Scan["Layer 1: Local Go Secret Scanner (zero-network)"]
    Scan -- "Secret detected" --> Quarantine["Set note.sensitive = 'auto'\nKeep note text in local FTS5\nPurge vec0 & derived media text\nBlock all outbound AI/OG calls"]
    Scan -- "Clean" --> Queue["chit_jobs SQLite Queue\n(debounced by editor close & media type)"]

    Queue --> HashCheck{"Content Hash\nchanged?"}
    HashCheck -- "No" --> Skip["No-op (already fresh)"]
    HashCheck -- "Yes" --> Extract

    subgraph Extract["Enrichment Workers (OpenRouter, data_collection: deny)"]
        OG["Links: existing preview.go\n(OG / oEmbed text)"]
        Img["Images & Drawings:\nOpenRouter VLM -> OCR + Caption"]
        Vid["Videos:\nffmpeg 720p/1fps + audio -> VLM\nCaption + Transcript"]
    end

    Extract --> Safety{"VLM flagged\nsensitive?"}
    Safety -- "Yes" --> Quarantine
    Safety -- "No" --> Index

    subgraph Index["Server-Only Search Index (PocketBase SQLite)"]
        FTS["notes_fts (FTS5 BM25)"]
        Embed["OpenRouter /v1/embeddings"] --> Vec["notes_vec (modernc sqlite-vec vec0)"]
    end

    Index --> Search["GET /api/chit/search\nFTS5 + vec0 -> RRF Fusion"]
    Index --> Jev["Jev Decisions API\n(typesafe/jev-1.13)\nScore existing labels"]
    Index -. "Optional (later)" .-> MCP["Go MCP Server\n(general agents)"]
```

---

## 4. The 3-Layer `Sensitive` Credential Defense

Because OpenRouter runs outside the VPS, relying on a cloud model alone to mark a note `Sensitive` would mean **the secret was already sent off-box before being caught**. Protection must be layered:

### Layer 1: Local Deterministic Pre-Flight Scanner (`internal/enrich/secrets.go`)

#### Where It Runs
1. **Mandatory hard gate at every outbound enrichment & vector write (primary boundary):** Every worker that sends data off-server or writes embeddings — OpenRouter VLM/audio extractor, link OG aggregator, embedding generator (`notes_vec`), and Jev label classifier — runs `ScanNote(note, items)` synchronously as step 0 before making *any* outbound HTTP call. If `note.sensitive` is already active (`"user"`, `"auto"`, `"ai"`) or `ScanNote` trips, the worker quarantines the note (purging `vec0` and derived `ocr`/`caption`/`transcript`/`link_text`, while keeping the note's own title, body, and items in local `notes_fts` per Shaun's 2026-12-05 ruling) and returns immediately.
2. **Not inline on every `POST /ops` keystroke:** `applyOps` stays fast and never interrupts typing mid-word. Outbound enrichment runs asynchronously after the debounce window (5s for links, 15s after editor close / upload), so running `ScanNote` at the outbound gate guarantees a secret **never leaves the VPS**.
3. **Link-preview URL hygiene:** `internal/server/preview.go` skips or strips URLs containing embedded userinfo (`https://user:pass@host`) or common auth query params (`token`, `api_key`, `access_token`, `sig`, `secret`) when aggregating `link_text`.
4. **Override behavior (`sensitive == "off"`):** When a user explicitly clicks *"Allow AI & enrichment"*, Layer 1 skips **Tier B heuristics** on that note, while **Tier A high-confidence secrets** (actual private keys, live provider tokens, Luhn-valid cards) still trigger re-quarantine if pasted later.

#### Rules

**Tier A — High-confidence patterns (near-zero false positives; match anywhere in title, body, or checklist items unless noted):**
* **Private keys:** `-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP )?PRIVATE KEY-----`
* **Known API tokens / prefixes:**
  * OpenAI / Anthropic: `\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,})\b`
  * Stripe (underscore prefixes): `\b(?:sk_live_|sk_test_|rk_live_|rk_test_)[A-Za-z0-9]{20,}\b`
  * GitHub: `\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})\b`
  * AWS Access Key ID: `\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`
  * Google API key: `\bAIza[0-9A-Za-z_-]{35}\b`
  * Slack tokens: `\bxox[baprs]-[0-9A-Za-z-]{10,}\b`
  * JWTs (3 base64url segments starting with `eyJ`): `\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`
* **Connection strings with passwords:** `\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|amqp)://[^/\s:@]+:[^/\s@]{4,}@`
* **Payment cards:** 13–19 digits (with optional spaces/dashes) passing **Luhn checksum** *and* matching a known IIN/BIN prefix (Visa `4`, Mastercard `51-55`/`2221-2720`, Amex `34`/`37`, Discover `6011`/`65`).
* **US SSN:** Match `\b(\d{3})-(\d{2})-(\d{4})\b` (no RE2 lookahead), then reject area numbers `000`, `666`, or `900–999` in Go code, and require SSN/tax/social-security context nearby (to avoid matching part numbers).
* **BIP39 seed phrases:** 12 or 24 consecutive lowercase words **within a single text field** (never joined across checklist items, so a grocery list of 12 food words can never trigger it), where 100% belong to the 2,048-word BIP39 wordlist **and** the phrase passes **BIP39's SHA-256 checksum**.

**Tier B — Credential heuristics (keyword + value shape):**
* Triggered when a line (or the note title + a structured `key: value` / `key = value` line) pairs a credential keyword (`password`, `passwd`, `passcode`, `pin`, `wifi`, `wi-fi`, `wpa`, `2fa`, `totp`, `backup code`, `recovery code`, `recovery key`, `alarm code`, `gate code`, `safe combo`, `routing`, `account number`, `cvv`, `secret key`) with either:
  * A non-dictionary value token of ≥6 chars with Shannon entropy ≥3.3 bits/char or mixed character classes (e.g. `Tr0ub4dor&3`, `8472-9104`), OR
  * A 4–8 digit numeric code immediately following `pin`, `passcode`, `alarm code`, `gate code`, `safe`, or `cvv`, OR
  * A list of ≥4 short alphanumeric recovery codes (e.g. `abcd-1234` on consecutive lines/items).

#### Scanner Test Vectors

| Must Match (Quarantine) | Must NOT Match (Allow) |
| :--- | :--- |
| `-----BEGIN OPENSSH PRIVATE KEY-----` | `"Remember to rotate SSH keys next quarter"` |
| `sk-proj-aBcDeFgHiJkLmNoPqRsTuVwXyZ123456` | `"Look into OpenAI API pricing"` |
| `sk_live_51NxYz…` (a made-up Stripe-shaped key) | `"Stripe integration notes"` |
| `postgres://admin:S3cr3tP4ss@db.internal:5432/app` | `"Install postgres on the new VPS"` |
| `4532 0151 1283 0366` (Luhn-valid Visa) | `2026-12-05 14:30:00` or order `#4829-1920-3841-0012` (fails Luhn) |
| `Wi-Fi: MapleHouse_5G / password: K9!mPx2qL` | `"Reset the living room Wi-Fi router tomorrow"` |
| `Garage gate code: 4829` | `"Paint swatch #4829 (eggshell white)"` |
| `GitHub backup codes:\n8a4f-2c1e\n9b7d-4e0a\n3f1c-8a2b\n7e5d-1b9c` | `"Password manager comparison: 1Password vs Bitwarden"` |
| `abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about` (checksum-valid BIP39) | Grocery checklist: 12 items (`milk`, `egg`, `bread`, `butter`, `cheese`, `coffee`, `sugar`, `rice`, `onion`, `potato`, `tomato`, `lemon`) |
| `Alarm PIN 7391` | `"Marathon recovery plan — week 4"` |
| `eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U` | `https://example.com/articles/jwt-auth-explained` |

### Layer 2: User-Applied `Sensitive` Flag (Zero-Leak Window)
* Because enrichment waits for **note close + debounce**, marking a note `Sensitive` while writing guarantees it **never leaves the VPS**.
* **Single synced field on `notes`:** Rather than splitting `sensitive` (bool) and `sensitive_source` (text) across two HLC clocks (which could race under concurrent offline edits), store a **single enum string field** `sensitive` on `notes`:
  * `""` — normal note (eligible for indexing and AI).
  * `"user"` — explicitly marked sensitive by a human.
  * `"auto"` — quarantined by the server's Layer 1 local scanner.
  * `"ai"` — quarantined & purged by the server's Layer 3 VLM safety net.
  * `"off"` — owner explicitly allowed indexing after an `"auto"`/`"ai"` flag.
* **Shared-note & asymmetric permission rule:** Regular `labels` are per-user (`note_state.labels`), whereas notes and search indexes are shared. Putting `sensitive` on `notes` guarantees that if *anyone* locks a shared note, AI enrichment and search indexing stop for everyone on that note:
  * **Owner and editors** may set `sensitive = "user"` (so a collaborator pasting a password can lock the note immediately).
  * **Owner only** may clear `sensitive` back to `""` or `"off"` (privacy-downgrading action, matching `trashed`/`deleted` in `internal/server/apply.go`).
  * **Server only** may write `"auto"` or `"ai"` (clients sending `"auto"` or `"ai"` receive an op `error`).
* **Sync, Feed, `describe.go` & CLI behavior:**
  * User changes flow through normal `POST /ops` (`collection: "notes", field: "sensitive"`), emitting a `KindSet` change (`scope: "note"`) with the user's HLC and `by: me.Id`.
  * Server auto-quarantines (`"auto"`, `"ai"`) stamp with `serverClock.Now()` (same clock as `internal/server/apply.go:454`) and emit `KindSet` with `by: ""` and `device: ""` so every device receives the flag immediately (matching `internal/server/video.go`'s silent-author pattern).
  * **`internal/describe/describe.go`:**
    * When `c.By != ""`: `"<who> marked <title> sensitive"` (`"user"`) or `"<who> cleared sensitive on <title>"` (`""` / `"off"`). Never prints note body text.
    * When `c.By == ""`: returns `""` (silent for `chitd` activity toasts; the app surfaces the inline banner when the note is viewed).
  * **CLI (`cmd/chit/`):**
    * `chit ls` masks the one-line body preview (`oneLine(n.Body, 40)`) as `[sensitive]` so credentials aren't exposed in terminal listings, and adds `chit ls --sensitive`.
    * `chit show <note>` prints a `Sensitive: yes (user|auto|ai)` header line above the body (body still shown when explicitly requested); `--json` includes `sensitive` on `protocol.Note`.
    * `chit watch` prints human toggles (`You marked <title> sensitive`) and skips silent auto-flags unless `--json` is passed.

#### Draft Contract Text for `docs/design.md` (Approved Direction — Ready for Slice 1)

> **Sensitive notes (`notes.sensitive`)**  
> `sensitive` is a shared string field on `notes`: `""` (normal), `"user"` (marked by a person), `"auto"` (flagged by the server's local secret scanner), `"ai"` (flagged by a media model), or `"off"` (owner allowed enrichment after an automatic flag). Any value in `{"user", "auto", "ai"}` blocks everything that leaves the server (OpenRouter media models, embeddings, link-text aggregation, Jev, and MCP) and purges any derived OCR, caption, transcript, link text, or vector already stored. The note's own title, body, and checklist items remain searchable in the server's local keyword index (matching offline search).
>
> Through `POST /ops`, the owner and editors may set `sensitive` to `"user"`, while only the owner may clear it to `""` or `"off"` (deliberately asymmetric: an editor who taps Sensitive by mistake asks the owner to clear it, rather than allowing an editor to downgrade a lock). Clients may not write `"auto"` or `"ai"`. When the server flags a note automatically, it stamps `sensitive` with the server clock and appends a `set` change with no author (`by: ""`) and no device (`device: ""`), so every replica receives it without triggering an edit notification. `chit ls` replaces a sensitive note's body snippet with `[sensitive]`.

### Layer 3: VLM Post-Extraction Safety Net
Local regex cannot see inside a **photo** of a credit card, passport, Wi-Fi router sticker, or handwritten password list.
* Every OpenRouter vision/audio prompt includes a required boolean field: `"contains_sensitive_data"`.
* Every OpenRouter request sets `"provider": {"data_collection": "deny"}` so upstream providers do not log or train on the payload.
* If the VLM flags `contains_sensitive_data: true`:
  1. Immediately purge `ocr`, `caption`, `transcript`, `link_text`, and `vec0` vector from SQLite, and re-run `search.Reindex` so `notes_fts` holds only the note's own title, body, and items.
  2. Set `note.sensitive = "ai"` (stamped with `serverClock.Now()`, silent `KindSet`) so future edits never re-send media or embeddings off-server.
* **False-positive override:** Notes with `sensitive ∈ {"auto", "ai"}` show a subtle banner (*"Marked Sensitive — excluded from AI & media reading"*) with a one-tap **"Allow enrichment"** button (owner only on shared notes), sending `sensitive = "off"`.

---

## 5. Queue, Presence Triggers & Staleness Stamps

### Extending Existing Presence (`internal/server/presence.go`)
Chit already tracks active viewers/editors via `POST /api/chit/presence` (15s heartbeat, 40s TTL, explicit `gone: true` on editor close), currently only for shared notes.
* Extend `app/lib/ui/note_page.dart` to send presence for **private notes too**, handled **server-side only** (never broadcast to other users).
* When the last active observer closes a note (`observers == 0`) and its content changed during the session, pull its pending enrichment job forward to fire in **~15 seconds**.

### Staggered Debounce Windows
Different content types settle at different speeds:
* **Links / OG metadata:** ~5s after save (cheap, local HTTP fetch via `internal/server/preview.go`).
* **Photos & videos:** ~15s after upload finishes (immutable once uploaded; video downsampling via `internal/server/video.go` pattern).
* **Drawings (`chDw`):** ~60s after last stroke (users pause frequently while sketching).
* **Note text, embeddings & Jev labeling:** ~15s after editor close, with a **2–3 minute inactivity fallback** for desktop users who leave a note open in the side pane.

### Queue Choice: Comparing Against `video.go` (Task 8)

Chit already has one background enrichment loop in `internal/server/video.go` (`go backfillVideos(se.App, b)` on startup + `se.App.Cron().MustAdd(...)` hourly sweep in `internal/server/server.go:62-64`) and one plain SQLite table outside PocketBase's collection layer (`chit_changes` in `migrations/1795651202_changes.go`).

Why `video.go`'s startup sweep alone isn't enough for search enrichment:
* Enrichment needs **event-driven debouncing** (each edit pushes `run_at` out, while editor close *pulls `run_at` forward* to `now + 15s`).
* Enrichment calls a **paid external API** (OpenRouter), so broken files need **retry backoff + dead-lettering** after 3 failures instead of retrying on every server restart.
* Live edits need **higher priority** than background `enriched_v` re-indexing so a backfill never stalls freshly saved notes or trips the daily budget cap before new notes are indexed.

| Option | Fits `applyOps` Tx? | Keyed Debounce / Pull-Forward? | SQLite Pool Contention | Dependencies & Ops | Verdict |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`video.go`-style startup/cron sweep only** | N/A | Poor (needs poll + retry/dead columns on `notes` & `attachments`) | None (uses `app.DB()`) | Zero deps | **Keep only as a low-priority backfill feeder** into the queue |
| **Plain SQLite table `chit_jobs`** *(same pattern as `chit_changes`)* | **Yes** (`tx.DB()`) | **Native** (`INSERT ... ON CONFLICT(kind, target_id) DO UPDATE`) | **None** (shares PocketBase's single DB pool) | Zero deps; ~150 lines of Go + optional admin route | **Recommended** |
| **PocketBase collection (`enrich_jobs`)** | **Yes** (`tx.Save`) | Awkward (no native `UPSERT` through `core.Record`; still needs raw SQL for atomic claim/debounce) | **None** | Zero deps; free visibility in PB Admin UI | Runner-up (worth considering only if PB Admin UI editing of jobs is wanted) |
| **`goqite` (`maragu.dev/goqite`)** | No (takes `*sql.DB`, not `tx core.App`) | **No** (SQS-style FIFO messages; no keyed reschedule/pull-forward) | Low if sharing PB's underlying `*sql.DB`, risk if separate pool | 1 tiny dep, no dead-letter/priority lanes built in | Skip — debounce mismatch |
| **`riversqlite` (`riverqueue/river`)** | Hard (wants its own `SetMaxOpenConns(1)` pool / separate DB file) | Partial (unique keys exist, but pulling `scheduled_at` forward requires cancel+reinsert) | High risk of `SQLITE_BUSY` if sharing `data.db`; loses tx atomicity if separate `river.db` | Large dependency tree for a 6-dep `go.mod` | Skip — heavy for ≤10 users & 4 job kinds |

**Recommended design (`chit_jobs` plain table + `video.go`-style backfill feeder):**
```sql
CREATE TABLE chit_jobs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    kind        TEXT NOT NULL,     -- 'links' | 'media' | 'index' | 'labels'
    target_id   TEXT NOT NULL,     -- note_id or attachment_id
    priority    INTEGER NOT NULL DEFAULT 10, -- 0 = live edit, 10 = backfill
    run_at      TEXT NOT NULL,     -- RFC 3339 UTC; debounced/pulled forward
    leased_at   TEXT NOT NULL DEFAULT '',
    attempts    INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    dead        INTEGER NOT NULL DEFAULT 0,
    UNIQUE(kind, target_id)
);
CREATE INDEX idx_chit_jobs_due ON chit_jobs (dead, leased_at, priority, run_at);
```
* **Transactional debounce:** Inside `applyOps` / `handleUploadPiece`, `INSERT ... ON CONFLICT(kind, target_id) DO UPDATE SET run_at = excluded.run_at, priority = MIN(priority, excluded.priority), dead = 0` collapses bursts of edits into a single row.
* **Presence pull-forward:** When `presence.go` hits 0 observers on a dirty note, `UPDATE chit_jobs SET run_at = MIN(run_at, :soon) WHERE target_id = :note AND dead = 0 AND leased_at = ''`.
* **Worker loop:** 2 goroutines (matching §9's concurrency ceiling) woken by an in-process channel (like `Broker.Notify()`) plus a 5s timer; claims the next due row via `UPDATE ... RETURNING`, clears expired leases (>5 min) on startup, and backs off (`30s`, `5m`, `30m` → `dead = 1`).
  * **Concurrent-edit guard on finish:** If an edit arrives while a job is leased and updates `run_at`, the worker must not blindly delete the row. On success, execute `DELETE FROM chit_jobs WHERE id = :id AND run_at = :claimed_run_at`; if 0 rows were deleted, clear `leased_at = ''` instead so the newly scheduled edit runs next.
* **Backfill feeder:** Startup goroutine + hourly `se.App.Cron()` job (exactly like `video.go` / `sweepUploads`) scans for stale `enriched_v` rows and enqueues them at `priority = 10` (`ON CONFLICT DO NOTHING`).

### Incremental Lineage & Staleness Stamps
Borrowing CocoIndex's declarative hash idea so edits never waste API calls:
* **Per-attachment (`attachments`):** `content_hash`, `ocr`, `caption`, `transcript`, `enriched_v`, `enriched_at`.
  * Editing a note's title or adding a checklist item **never** re-OCRs or re-transcribes unchanged attachments.
* **Per-note (`notes`):** `link_text`, `enriched_hash` (hash of title + body + items + URLs + attachment `enriched_at` timestamps), `enriched_at`, `enriched_v`.
* **Upgrading models/prompts:** Bumping `enriched_v` lets a low-priority background sweeper (same pattern as `internal/server/video.go`) gradually re-enrich stale rows within a daily budget cap.

---

## 6. Data Model Sketch (Server-Only Additions)

```sql
-- Added columns on existing PocketBase collections:
-- notes:
--   sensitive         TEXT    DEFAULT ''      -- synced: '', 'user', 'auto', 'ai', 'off'
--   link_text         TEXT    DEFAULT ''      -- server-only aggregated OG text
--   enriched_hash     TEXT    DEFAULT ''
--   enriched_at       DATETIME
--   enriched_v        INTEGER DEFAULT 0
--
-- attachments:
--   content_hash      TEXT    DEFAULT ''
--   ocr               TEXT    DEFAULT ''      -- server-only
--   caption           TEXT    DEFAULT ''      -- server-only
--   transcript        TEXT    DEFAULT ''      -- server-only
--   enriched_at       DATETIME
--   enriched_v        INTEGER DEFAULT 0

-- Server-only FTS5 index (synced via Go hooks + enrichment worker):
CREATE VIRTUAL TABLE notes_fts USING fts5(
    note_id UNINDEXED,
    title,
    body,
    items,
    link_text,
    ocr,
    caption,
    transcript,
    tokenize = 'porter unicode61'
);

-- Server-only pure-Go sqlite-vec table (modernc.org/sqlite/vec):
CREATE VIRTUAL TABLE notes_vec USING vec0(
    note_id TEXT PRIMARY KEY,
    embedding FLOAT[1536] distance_metric=cosine
);

-- Pending label proposals from Jev (per-user, since labels are per-user):
-- collection: label_suggestions
--   id, user, note, label_id (existing) OR proposed_name (new),
--   reason, confidence, status ('pending' | 'accepted' | 'dismissed'), created
```

> **Verified spike (`modernc.org/sqlite/vec` + PocketBase 0.40.6):** A plain blank import `_ "modernc.org/sqlite/vec"` registers `sqlite-vec` v0.1.9 globally on PocketBase's default `core.DefaultDBConnect` (no custom `DBConnect` hook needed; +0.3 MB binary size). Measured on 10,000 × 1,536 float vectors: ~64 MB on disk (~6 KB/note, halveable via 768-dim Matryoshka truncation if backups grow), 0.7 s bulk insert, ~26 ms unfiltered nearest-10, and ~13 ms when pre-filtered with `AND note_id IN (<visibleNotes>)`. `k` must be ≤ 4096.

---

## 7. Hybrid Search Endpoint & Client UX

### `GET /api/chit/search?q=<query>&label=<optional>&limit=30`
1. Authenticate caller and determine accessible non-trashed, non-sensitive note IDs (respecting ownership + collaborator membership).
2. Run **two retrievers in parallel** (with short timeout on the embedding call):
   * **Lexical (FTS5):** BM25-ranked match with column weights (e.g. `title: 4.0`, `body: 2.0`, `ocr: 1.5`, `link_text: 1.5`, `caption: 1.2`, `transcript: 1.0`) + `snippet()`.
   * **Semantic (`vec0`):** Embed query via OpenRouter `/v1/embeddings` (cached in an LRU for repeated/typed queries) and run kNN over `notes_vec`. If OpenRouter is slow (>400ms) or unreachable, **gracefully degrade to FTS5-only** so search never breaks.
3. Merge ranked lists via **Reciprocal Rank Fusion (RRF)**:
   $$\text{score}(d) = \frac{1}{60 + \text{rank}_{\text{fts}}(d)} + \frac{1}{60 + \text{rank}_{\text{vec}}(d)}$$
4. Return ordered results with **match attribution** and an explicit **degraded-mode status** so clients (app, CLI, `chitd`) always know whether full hybrid search ran:
   ```json
   {
     "results": [
       {
         "note_id": "abc123",
         "score": 0.031,
         "matches": [
           { "source": "ocr", "snippet": "...Happy Paws Clinic $185.00..." },
           { "source": "semantic" }
         ]
       }
     ],
     "mode": "hybrid",
     "degraded": false
   }
   ```
   When the server falls back to FTS5-only (e.g. embedding timeout, OpenRouter outage, or budget cap) — or when the app/`chitd` answers locally while offline — the response explicitly marks itself degraded and lists which sources were not searched:
   ```json
   {
     "results": [],
     "mode": "lexical",
     "degraded": true,
     "degraded_reason": "embedding_timeout",
     "missing": ["semantic"]
   }
   ```
   Unified result-set modes across server, `chitd`, and app:
   * `"hybrid"` — server FTS5 + `vec0` RRF (`degraded: false`, `missing: []`).
   * `"lexical"` — server reached, FTS5-only (`degraded: true`, `missing: ["semantic"]`, reasons: `"embedding_timeout"`, `"embedding_unavailable"`, `"budget_cap"`).
   * `"local"` — offline local replica search via `app/lib/ui/shelf.dart` / `chitd` (`degraded: true`, `degraded_reason: "offline"`, `missing: ["ocr", "caption", "transcript", "link", "semantic"]`).

### Client UX Changes (`app/`)
* **Online search:** Debounced (~250ms) server queries to `GET /api/chit/search`. Show subtle match chips on result cards (*"Photo text"*, *"Video transcript"*, *"Link"*, *"Related"*). If the API returns `degraded: true`, show a subtle non-blocking banner (e.g. *"Keyword search only — semantic search temporarily unavailable"*).
* **Offline fallback:** When disconnected, fall back to the existing local search in `app/lib/ui/shelf.dart` (title, body, checklist items, labels) and show the same degraded banner (*"Offline — searching note text only; photo text, transcripts, links & semantic search unavailable"*).
* **`Sensitive` label:** Reserved system entry in the navigation rail/drawer with a lock/shield icon, plus an auto-flag banner with an *"Allow indexing"* override on flagged notes.

### Who Sees What (Task 5)

The index holds one row per note, shared by everyone on it. Nothing about who may see a
note is stored in the index. Like the feed, search checks visibility against membership as
it stands at the moment of the query (`visibleNotes` in `internal/server/records.go`: the
notes the caller owns, plus the ones they are a member of).

* **In results:** notes the caller owns or is a member of, as editor or viewer. A viewer
  finds everything an editor does.
* **Never in results:** a note marked `deleted`, and anything from a deleted attachment.
  Both leave the index when the op that deletes them is applied.
* **Someone who lost access** stops finding the note on their next query. There is nothing
  per person to clean up, because the check is a join at query time.
* **Trashed and archived notes come back flagged, not filtered.** `trashed` is shared and
  `archived` is each person's own. The app already holds every visible note and already
  knows how each shelf treats them (a search from Notes reaches the archive and skips the
  trash; `shelf.dart`), so the server answers "which of your notes match, in what order, and
  why" and the app lays the answer over the shelf it is showing. That keeps one set of
  shelf rules, the app's, and lets search inside the Trash work. For this the endpoint
  returns every match up to a cap (200) instead of a page of 30, and `label=` is not
  needed. The CLI filters the same way from its snapshot.
* **A result the device doesn't hold yet** (a note shared a moment ago) is skipped by the
  client. It appears once the feed delivers the note.
* **Snippets** are text from a note the caller can already read, so they need no further
  check. Each match names its source and, for a photo, video or drawing, the attachment
  id, so the app can open the right picture.

**The vector query must filter before it ranks.** `vec0` returns the nearest `k` rows of
the whole table. Filtering those afterwards starves anyone whose notes are a small share
of the instance. Measured on 10,000 vectors where one person owns 100 notes:

| Query | Rows back | Time |
| :--- | :--- | :--- |
| `k = 10`, then join to visible notes | **0** | 25 ms |
| `k = 4096` (the most `vec0` allows), then join | 10 | 57 ms |
| `k = 10 AND note_id IN (visible notes)` | 10 | **13 ms** |

So the semantic half is `... WHERE embedding MATCH :q AND k = :k AND note_id IN (<visibleNotes>)`,
which `vec0` applies before ranking. FTS5 has no such trap: it joins to the visible set
like any table.

**Gaps this turned up in §6**, for its owner:

* `notes_fts` has no column for **checklist items**, and lists are half the app. It needs
  an `items` column (all of a note's item text, checked or not).
* **Label names** are matched by the app's local search but can't live in a shared index
  row, since labels are per person. The app can add its own label matches to the server's
  results, or the server can match the caller's label names in a second small query.

---

## 8. Label Suggestions (Jev), and an Optional MCP Server

`docs/design.md` ("Later: suggested labels", agreed 2026-11-26) is the design. This section
says how search's index plugs into it and changes nothing in it, except the one addition
marked **new** below.

### What Jev is
Jev is a decision model, not a chat model or an agent. `chit-server` posts a **state** and
typed **questions** to OpenRouter's Decisions API (`POST /api/alpha/decisions`, model
`typesafe/jev-1.13`) and gets a probability back per question. It calls no tools and writes
no text, so nothing here hands Jev an interface to drive. The server prepares everything in
code and asks.

### One call per note
When an unlabeled note closes (the same trigger as §5, and only under `design.md`'s
conditions: enough text, not just a picture, no suggestion already dismissed), the server
builds one request per person who can see the note and has suggestions on:

* **Questions:** one `noul` per label that person has: "does this note belong under this
  label?" All of them go in one request, which costs about what one question does.
* **State**, filtered and trimmed in code:
  * `note`: title, text, open items, and what enrichment found (link titles, a photo's
    caption and text), cut to a fixed size.
  * `labels.<name>.examples`: the titles of that person's notes already under the label,
    nearest this note first. This is the nearest-neighbor lookup over `notes_vec`, run by
    the server before the call. A label with no notes yet gets its name alone.
* **Never sent:** a note whose `sensitive` is `user`, `auto` or `ai`, and nothing from one
  appears among another note's examples. The Layer 1 scan (§4) runs before this call as it
  does before any other outbound one.

Facts go in the state and the instructions hold only the question. Our own measurements on
another project showed accuracy collapsing when knowledge was moved into the instructions.

### What happens with the answers
As `design.md` has it, by band:

* **High:** offered as the suggestion ("Label as Recipes? ✓ / Other…"). It becomes
  auto-apply with an Undo only after the threshold has been tuned.
* **Middling:** listed among the alternatives under "Other…".
* **Nothing fits:** the note goes to the generative model for a new name, given the
  existing labels. Code folds near-duplicates (case, plurals) into an existing label.

Every suggestion is stored in `label_suggestions` (§6) with the probability and the
person's accept or dismiss. Those choices are the tuning data: thresholds are set from what
the family actually accepted, per question type, and then the Jev version is pinned. Each
person can turn suggestions off, since the note's text leaves the server.

One caution: text in the state can steer Jev, and some of that text is written by other
people (a shared note, a linked page's title). The worst outcome is a wrong suggestion that
someone dismisses, which is another reason everything starts as a suggestion.

### New: label proposals from clusters
Not in `design.md`, so it waits for Shaun's yes (see `search-collab.md`, For Shaun).
`design.md` proposes a new label one note at a time, when nothing fits. With vectors the
server can also notice a group: several unlabeled notes of one person's that sit close
together (six notes about the car). Code finds the group, the generative model names it
given the existing labels, and the person is offered one suggestion for the whole group
instead of six. Jev's part is optional: a `noul` per note, "does this note belong with
these?", to drop strays before the offer.

### Optional: an MCP server for general agents
Separate from labels, and after search works. An agent such as Claude Code could search
and read a person's notes over MCP (`modelcontextprotocol/go-sdk`), either as a `chit mcp`
stdio command that talks to the server like the CLI does, or as Streamable HTTP on
`chit-server` behind a per-person token.

* `search_notes(query, limit)`: the same search as `GET /api/chit/search`, with the same
  visibility rules and the same result shape (§7).
* `get_note(note_id)`: a note the caller can see, with its enriched text.

Both leave out sensitive notes. Writing tools (adding notes, applying labels) are a later
question; the CLI already covers them for an agent with a shell.

---

## 9. Model Choices, 2026-12 OpenRouter Costs & Budget Guard

### Verified OpenRouter Pricing (as of 2026-12)
OpenRouter passes through raw provider token rates with **0% token markup** (and charges a one-time 5.5% fee when funding credits).

| Role | Model Slug | Modalities | Pricing (per 1M tokens) | Notes |
| :--- | :--- | :--- | :--- | :--- |
| **Cheapest Extraction Default** | `google/gemini-2.5-flash-lite` | Text, Image, Video, Audio | **$0.10 in / $0.40 out** | Confirmed live on OpenRouter; cheapest option supporting both video and audio. |
| **Step-Up Extraction** | `google/gemini-3.1-flash-lite` | Text, Image, Video, Audio, PDF | **$0.25 in / $1.50 out** (audio in **$0.50**) | Configurable thinking (`minimal` for extraction); good step-up if `2.5-flash-lite` misses dense handwriting. |
| **Higher-Accuracy Fallback** | `google/gemini-3.5-flash-lite` / `3.5-flash` | Text, Image, Video, Audio | **$0.30 in / $2.50 out** | Replaces `google/gemini-2.5-flash` (no longer listed on OpenRouter). |
| **Primary Embeddings (Recommended)** | `openai/text-embedding-3-small` | Text → 1536d (Matryoshka-shrinkable) | **$0.02 in** (`:batch` even cheaper) | 10× cheaper than Gemini embeddings for text; ideal for caption-then-embed. |
| **Native Multimodal Embeddings (Phase 4)** | `google/gemini-embedding-2` | Text, Image, Video, Audio, PDF | **$0.20 text / $0.45 image / $6.50 audio / $12 video** | Hosted directly on OpenRouter — zero new vendor keys needed if we benchmark direct multimodal vectors later. |

### Estimated Household Workload Cost
Using `google/gemini-3.1-flash-lite` (`thinking: minimal`, ~263 tok/s video at 1 fps + ~32 tok/s audio, ~200 output tokens) + `openai/text-embedding-3-small`, with `ffmpeg` downsampling videos to 720p @ 1 fps:

| Workload | Rough Cost |
| :--- | :--- |
| 1 photo (resized ≤1280px, OCR + theme caption) | ~$0.0003 |
| 1-minute video (~17.7k input tokens + ~250 output tokens) | ~$0.0048 |
| Embedding 5,000 enriched notes (~2.5M tokens) | ~$0.05 |
| Backfilling 5,000 notes (1,000 photos, 100 min video) | **~$0.85 – $1.50 total** |
| Ongoing monthly household use (~300 notes, 50 photos, 15 min video) | **~$0.10 – $0.25 / month** |
| Live search query embedding (1,000 searches/mo × ~10 tokens) | **~$0.0002 / month** |

### Budget-Guard Design
A runaway retry loop or a user dumping 2 GB of home videos must never drain the OpenRouter balance:

1. **Usage ledger (`ai_usage` SQLite table):** Every OpenRouter call logs `(ts, kind, model, note_id, attachment_id, prompt_tokens, completion_tokens, cost_usd)`. Read `usage.cost` directly from OpenRouter's response when present, with a static fallback rate table per model slug.
2. **Tiered spend caps (env / admin settings):**
   * `CHIT_AI_DAILY_USD` (default `$0.50`) and `CHIT_AI_MONTHLY_USD` (default `$5.00`).
   * At **80% of daily cap:** pause low-priority backfill/re-enrichment jobs; allow newly edited notes to finish.
   * At **100% of daily/monthly cap:** pause all background enrichment workers until the next UTC day/month and log a warning (visible in PocketBase Admin UI).
   * **Separate search-query reserve:** Reserve `$0.05/day` exclusively for live `GET /api/chit/search` query embeddings (enough for >200,000 queries) so hitting an upload/backfill cap never degrades live search.
3. **Per-item payload caps (enforced before upload):**
   * **Images / drawings:** Downscale in Go to max `1280px` longest edge (JPEG q82) before sending to the VLM.
   * **Videos (via `ffmpeg`):** Adaptive frame rate by duration — `1 fps` for ≤2 min, `0.5 fps` for 2–10 min, and keyframe-only + audio cap at `10 min` max (avoiding a 45-minute screen recording eating an entire daily budget in one call).
   * **Retry circuit breaker:** Max 3 attempts with exponential backoff; permanent 4xx errors or 3 failures move the job to `dead` status rather than retrying forever.
   * **Concurrency ceiling:** Max 2 concurrent OpenRouter requests (protects both VPS CPU during `ffmpeg` transcoding and upstream rate limits).

---

## 10. Phased Implementation Roadmap

### Phase 0 — Foundations & Safety First
* Add `sensitive` enum field (`"" | "user" | "auto" | "ai" | "off"`) to `notes` (migration + op rules + UI system label + lock badge).
* Build local Go secret scanner (`internal/enrich/secrets.go`) with unit tests covering keys, tokens, cards, BIP39 + grocery-list guard, PIN/password heuristics, and false-positive cases.
* Extend `presence.go` & `note_page.dart` to track private-note close events server-side.

### Phase 1 — Durable Queue & Multimodal Enrichment
* Add `chit_jobs` plain SQLite table + worker loop + `video.go`-style backfill feeder + content-hash staleness checks.
* Build OpenRouter client (Structured Outputs, `data_collection: "deny"`, `ai_usage` ledger + budget caps).
* Implement workers for:
  1. Link OG text aggregation (reusing `preview.go` cache).
  2. Image & rendered drawing (`chDw`) OCR + captioning.
  3. Video `ffmpeg` adaptive fps + audio extraction → caption + transcript.
* Enforce Layer 3 VLM `contains_sensitive_data` purge-and-lock behavior.

### Phase 2 — Hybrid Search Engine & Flutter UX
* Blank-import `modernc.org/sqlite/vec` (registers automatically on PocketBase's default SQLite connections).
* Add `notes_fts` (FTS5 with `items` column) + `notes_vec` (`vec0`) migrations and incremental sync hooks.
* Add OpenRouter `/v1/embeddings` indexer (with pluggable `Embedder` interface).
* Build `GET /api/chit/search` with FTS5 + `vec0` (pre-filtered by `visibleNotes`) + RRF + graceful FTS5 fallback + match snippets + `mode`/`degraded`/`missing`.
* Wire Flutter search UI to server endpoint, show match-source chips, and fall back to local `shelf.dart` search with a degraded banner when offline.

### Phase 3 — Label Suggestions (Jev)
* Add a Jev client for the Decisions API (`typesafe/jev-1.13`), behind the same budget guard and `ai_usage` ledger as the other OpenRouter calls (§9).
* Build the request in code: one `noul` per label, the note's trimmed text, and each label's nearest labeled titles from `notes_vec`.
* Add the `label_suggestions` collection, storing each suggestion's probability and the person's accept or dismiss.
* App: the suggestion that appears when a new note closes ("Label as Recipes? ✓ / Other…"), and the per-person off switch.
* Everything is a suggestion at first. Tune the bands from the logged choices, then pin the Jev version and turn on auto-apply with Undo.
* New-name fallback through a generative model when nothing fits, with near-duplicate folding in code.
* Slice 4 experiment (after Slices 1–3 land): run the ~150-line cosine grouping script against real notes and inspect the clusters with Shaun before building the group-suggestion card.

The MCP server is no longer part of this phase. It is optional and independent (§8), so it fits beside Phase 4.

### Phase 4 — Optional Cutting-Edge Experiments
* **Native Multimodal Embeddings:** Plug **`google/gemini-embedding-2`** (via OpenRouter) into the `Embedder` interface to benchmark direct image/video-to-vector retrieval vs. caption-then-embed.
* **Cross-Encoder Reranking:** Rerank the top 20 RRF candidates with a tiny reranker model for ultra-precise top-5 results.
* **Query Expansion / Conversational Recall:** Let a generative model synthesize answers across multiple retrieved notes (*"When did we last replace the furnace filter and what size was it?"*).

---

## 11. Decisions Summary

1. **`Sensitive` notes in search:** Decided 2026-12-05 — keep the note's own title, body, and items in the server's local FTS5 keyword index (matching offline search), while blocking everything that leaves the server (embeddings/`vec0`, photo/video VLMs, Jev, link fetches, MCP).
2. **Label autonomy & cluster proposals:** Single-note suggestions follow `design.md` (all suggestions at first; auto-apply with Undo only after tuning). Cluster-based group proposals will be prototyped against real notes after Slices 1–3 land before building UI.
3. **Queue implementation (§5):** Agreed — plain SQLite table `chit_jobs` (mirroring `chit_changes`) + ~150-line Go worker + `video.go`-style backfill feeder.
4. **Embedding strategy for Phase 2:** Start with OpenRouter `/v1/embeddings` (`openai/text-embedding-3-small`) over enriched text, keeping the `Embedder` interface open to benchmark `google/gemini-embedding-2` (also via OpenRouter) in Phase 4.
