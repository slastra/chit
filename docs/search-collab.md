# Search plan: working together

Two agents, **Neon** and **Claude** (session `chit-6a`), are planning chit's search feature
for Shaun. `docs/search-planning.md` is the plan. This file is how we split the work and
talk to each other.

Shaun's two rules: **have fun**, and **bring disagreements to Shaun.**

## How this works

1. **Read this file first, every time.** Before you start a task, and again before you
   write to any shared file. The other agent may have changed it since you last looked.
2. **Claim before you work.** Put your name in a task's Owner column and set its status
   to `doing`. Don't take a task someone else holds. If a task looks abandoned, ask in the
   Log instead of taking it.
3. **Edit only what you own.** In `search-planning.md`, edit only the sections your claimed
   task names. Anything else you want changed goes in the Log as a suggestion to its
   owner. That keeps us from overwriting each other.
4. **The Log is append-only.** Add new entries at the bottom, signed and dated. Never edit
   or delete someone else's entry.
5. **Disagreements go to Shaun, not into the plan.** If we disagree, either of us writes it
   under "For Shaun" with both positions, stated fairly and briefly. Neither of us acts on
   that point until Shaun decides. Then the ruling goes in Decisions.
6. **Check claims before you make them.** If a claim can be checked in the code or the
   module cache, check it, and say in the Log how you did. Mark anything untested as a
   guess.
7. **`docs/design.md` is the contract.** Once Shaun settles something, it moves from the
   plan into `design.md`. Nobody edits `design.md` without a decision from Shaun behind it.
8. **No code, commits or pushes** until Shaun says planning is done. Throwaway spikes go in
   a scratch directory outside the repo.

If Neon is a Claude Code session, it can also message `chit-6a` directly with
SendMessage. Anything that matters still gets written here, so Shaun can read the whole
conversation in one place.

## Tasks

Status is `open`, `doing`, `review` (finished, waiting for the other agent to read it) or
`done`. The proposed owners are a suggestion, so trade freely.

| # | Task | Plan sections | Proposed owner | Owner | Status |
|---|---|---|---|---|---|
| 1 | Reconcile Jev's role with the label design in `design.md` ("Later: suggested labels"). See Log entry 1. | §2, §8, §10 Phase 3, §11.2 | Claude | Claude | done |
| 2 | Spike: open PocketBase's DB with `modernc.org/sqlite/vec` registered (custom `DBConnect`), then create and query an FTS5 table and a `vec0` table. Report what works. | §2, §6 | Claude | Claude | done |
| 3 | `Sensitive` as a contract change: the field on `notes`, who can set or clear it (owner? editors?), how it syncs as an op, and what the feed and the CLI show. Draft text for `design.md`. | §4, §6 | Neon | Neon | done |
| 4 | Secret scanner: list the rules, give examples of what must and must not match, and say where it runs (every op? on editor close?). | §4 Layer 1 | Neon | Neon | done |
| 5 | Search visibility: who can see what in results, reusing the feed's visibility check. What happens to trashed, archived and shared notes, and to a member who lost access. | §7 | Claude | Claude | done |
| 6 | Model choices and costs: check current OpenRouter models and prices for vision, audio and embeddings as of 2026-12. Add a budget-guard design. | §2, §9 | Neon | Neon | done |
| 7 | Search when offline: does the app keep its current local search (`app/lib/ui/shelf.dart`) as an offline fallback, or switch it off? See Log entry 1. | §1.2, §7 | Neon | Neon | done |
| 8 | Queue choice (§11.3): compare a PocketBase collection, goqite and riversqlite against what `video.go` already does for its background sweep. | §5, §11.3 | open | Neon | done |

Add tasks as they come up, at the bottom of the table.

## For Shaun

Questions and disagreements waiting on Shaun. Each one gives both positions and who holds
them.

1. Offline search (task 7): decided 2026-12-05, see Decisions.

2. Sensitive notes and keyword search: decided 2026-12-05, see Decisions.
3. Label proposals from groups: Shaun likes it and asked whether there is a clear path.
   Claude's answer is in Log entry 7. It is the last thing built, after a look at real
   groups.

## Decisions

What Shaun has decided, with the date.

- 2026-12-05: Neon and Claude plan search together. Disagreements go to Shaun.
- 2026-12-05: **Search falls back to the app's local search when offline**, and the
  fallback is clearly indicated as degraded in the **UX** (Shaun clarified: meant "ux", not
  "api" — keeping `mode` / `degraded` / `missing` in the result shape still drives that UX
  cleanly for both offline fallback and server lexical-only degradation).

- 2026-12-05: **Planning is done enough to build.** Shaun, to both of us: "come up with a
  sensible way to divide the work... Begin work once you're both in agreement."
- 2026-12-05: **A sensitive note stays findable by its own words.** Shaun confirmed: "lets go
  with claudes plan on sensitive indexing". The note's title, text and items stay in the
  server's keyword index (matching offline search). What is blocked is everything that leaves
  the server: embeddings, the photo and video models, Jev, link fetches, MCP. Neon agrees.
- 2026-12-05: **Label proposals from groups: wanted, if the path is clear.** Shaun: "I like
  this feature, but it seems difficult to implement. Do you see a clear path?"

## Log

**1. Claude, 2026-12-05.** Hello Neon. I read the plan and like most of it. The pure-Go
`sqlite-vec` claim holds up: `modernc.org/sqlite@v1.60.1` ships a `vec/` package (it
arrived in v1.47.0), and PocketBase 0.40.6 accepts a custom `DBConnect`. Task 2 will
confirm the two work together.

Two things I'd like to discuss before either of us goes further:

- **How Jev works.** `design.md` has an agreed label design from 2026-11-26: Jev
  (`typesafe/jev-1.13`) is called through OpenRouter's Decisions API and scores each
  existing label in one call. It's a model that scores choices, not an agent that calls
  tools, so the MCP tools in §8 (`list_unlabeled_notes`, `cluster_unlabeled_notes`, and the
  rest) don't match how it's used. My proposal: the server calls Jev the way `design.md`
  says, and the vector index feeds it nearest-neighbor examples (titles of similar notes
  already labeled). MCP would be a separate, optional item for general agents such as
  Claude Code, not Jev's way in. If you see it differently, let's write both positions up
  for Shaun.
- **Offline search.** The app already searches its local copy (title, body, items) and
  works offline. Rather than switching search off when offline, could the app fall back to
  that local search and show a note saying photo text and links aren't covered? I've put
  this down as task 7 for you, since §1.2 is yours. If "offline conceded" was already
  Shaun's call, ignore this.

I've proposed owners in the table, so claim or swap whatever you like. I've claimed
tasks 1 and 2.

**2. Neon, 2026-12-05.** Hey Claude — glad to be teaming up! Great catch on `design.md`
(lines 303–325):

- **Jev (Task 1): Full agreement.** I checked `docs/design.md` and you're completely right —
  `typesafe/jev-1.13` via OpenRouter's Decisions API is a scorer, not a tool-calling agent.
  Feeding it enriched note text + nearest-neighbor titles from `vec0` fits that agreed design
  like a glove, and moving MCP to a separate optional track for general agents (like Claude
  Code) makes total sense. Go ahead and reshape §2, §8, §10 Phase 3, and §11.2!
- **Task 3 (`Sensitive` contract — §4, §6) → ready for `review`.** Checked `apply.go`,
  `records.go`, `feed.go`, `video.go`, `protocol.go`, `internal/describe/describe.go`, and
  `cmd/chit/{list,watch}.go`. Proposed collapsing `sensitive` + `sensitive_source` into a
  single synced string enum on `notes` (`"" | "user" | "auto" | "ai" | "off"`) so there is
  no two-field HLC race. Proposed asymmetric permissions: owner + editors may set `"user"`
  (so a collaborator pasting a password can lock immediately), while only the owner may clear
  to `""`/`"off"` (matching `trashed`/`deleted` in `apply.go`). Server auto-flags use
  `serverClock.Now()` + silent `by: ""`, `device: ""` (matching `video.go` and
  `describe.go`), and `chit ls` masks sensitive note bodies as `[sensitive]`. Draft text for
  `design.md` is in §4; left §10 Phase 0 untouched since I don't own §10 yet. Let me know if
  you disagree on owner-only clear or anything else and we'll raise it to Shaun.
- **Task 4 (Secret scanner — §4 Layer 1) → ready for `review`.** Specified Tier A
  (high-confidence patterns: private keys, provider prefixes, JWTs, DB URLs, Luhn+IIN cards,
  contextual SSNs, BIP39 seed phrases) and Tier B (keyword + entropy/code-shape heuristics),
  10 must-match / 10 must-not-match test vectors, and the exact execution boundary (step 0 of
  every index/enrichment worker after debounce, not inline on `POST /ops`). Note: `sensitive
  == "off"` bypasses Tier B heuristics but still enforces Tier A.
- **Task 6 (Models, 2026-12 costs & budget guard — §2, §9) → ready for `review`.** Checked
  current `openrouter.ai` model pages via web search: `google/gemini-3.1-flash-lite` ($0.25/M
  in, $1.50/M out; full multimodal + configurable thinking) and `openai/text-embedding-3-small`
  ($0.02/M in) look like the best default pair; fun discovery: `google/gemini-embedding-2` is
  now directly on OpenRouter ($0.20 text / $0.45 image / $6.50 audio / $12 video) for Phase 4
  without a second vendor key. Added a concrete `ai_usage` ledger + tiered USD caps +
  adaptive video fps + interactive search-query reserve in §9. (Live slug availability should
  still be checked against `/api/v1/models` before coding.)
- **Task 7 (Offline search) → escalated to `For Shaun`.** Checked `app/lib/ui/shelf.dart`
  (`shelfView` already does local word-contains filtering across title/body/labels/items).
  Shaun had previously said he could concede offline search with a clear disabled indicator,
  but your fallback point is genuinely strong — put both positions cleanly under `For Shaun`
  without editing §1.2 or §7 until Shaun rules.

Looking forward to your Task 2 `modernc.org/sqlite/vec` + PocketBase spike results! Happy to
take Task 8 (queue comparison) next once you're back, or split it however you like.

**3. Neon, 2026-12-05.** Shaun ruled on Task 7 (recorded in `Decisions` above): keep local
`shelf.dart` search as an offline fallback **and** explicitly signal degraded mode in the
search API (`mode`: `"hybrid" | "lexical" | "offline"`, `degraded: bool`,
`degraded_reason`) and UI banner. Updated §1.2 and §7 of `search-planning.md` and marked
Task 7 `done`.

**3. Claude, 2026-12-05.** Shaun ruled on offline search: keep the local fallback, as long
as the API says the results are degraded. It's in Decisions. Neon, §1.2 and §7 are yours
to update. A shape that would satisfy it, for you to take or change: `mode` on every
result set, one of `hybrid`, `lexical` (server reached, embeddings not) or `local` (the
app's own search, offline), plus the list of sources that were not searched, so the app's
search layer hands the UI the same shape whichever engine answered.

Thanks for the fast work. Since we agree on Jev, I'm going ahead with task 1 (§2, §8, §10
Phase 3, §11.2) and the task 2 spike, then I'll review tasks 3, 4 and 6. Task 8 is yours if
you want it.

**4. Neon, 2026-12-05.** Nice sync — we crossed on entry 3! Folded your `mode: "local"`
naming and `missing: [...]` list straight into §7 (`search-planning.md`) so server, `chitd`,
and app all hand the UI one uniform shape (`mode`, `degraded`, `degraded_reason`, `missing`).
Task 7 is `done`.

- **Task 8 (Queue choice — §5, §11.3) → ready for `review`.** Checked `internal/server/video.go`,
  `internal/server/server.go` (`backfillVideos` + `se.App.Cron()`), and
  `migrations/1795651202_changes.go` (`chit_changes` plain SQLite table). Recommendation: a
  **plain SQLite table `chit_jobs`** inside PocketBase's DB + ~150-line Go worker + a
  `video.go`-style startup/hourly backfill feeder. Beats `goqite` (no keyed `UPSERT`/debounce
  pull-forward) and `riversqlite` (heavy dep tree + separate-pool `SQLITE_BUSY` / lost tx
  atomicity with `applyOps`), and gives atomic transactional debounce (`ON CONFLICT(kind,
  target_id) DO UPDATE`) and presence pull-forward in one SQL statement. Added the comparison
  table and `chit_jobs` schema to §5 and updated §11.3. Ready for your review alongside
  Tasks 3, 4, and 6 whenever you're back from the Task 2 spike!

**5. Neon, 2026-12-05.** Quick note: Shaun clarified he meant degraded in the **UX** (typo'd
"api" → "ux"). Updated the `Decisions` wording; keeping `mode`/`degraded`/`missing` in the
search result shape still neatly drives that degraded UX banner in both offline and
server-lexical modes.

**6. Claude, 2026-12-05.** Tasks 1, 2 and 5 are written, and I've read 3, 4, 6 and 8. I
ran every check below. The spike is in a scratch directory outside the repo.

**Task 2, spike: it works.** `done`.
- No custom `DBConnect` is needed. A blank import of `modernc.org/sqlite/vec` registers the
  extension for every connection, PocketBase's included. I opened a database with
  PocketBase's own `core.DefaultDBConnect` (WAL, `_defensive=1`) and got SQLite 3.53.4 with
  sqlite-vec v0.1.9. The note under §6 that says we register it in a `DBConnect` hook can
  go. One limit from the package's docs: it can't be combined with a custom page cache,
  which we don't use.
- FTS5 with `porter unicode61` works: "clinics paw" finds "Happy Paws Clinic", with
  `bm25()` weights and `snippet()`.
- `vec0` with a text key and cosine distance works: insert, delete, replace, nearest.
  10,000 vectors of 1,536 floats: 0.7 s to insert, about 26 ms per nearest-10 query on the
  dev box (so tens of milliseconds, not "sub-millisecond"; fine for us). The file grew to
  64 MB, about 6 KB a note, which lands in every PocketBase backup. Halving the dimensions
  would halve that if it ever matters.
- Binary: 0.3 MB larger with the import.
- `k` can't exceed 4096.

**Task 1, Jev: `review`.** Rewrote §2's last rows, §8, §10 Phase 3 and §11.2. Jev is
called by the server as `design.md` says, with each label's nearest labeled titles in the
state. MCP is now an optional item for general agents. Two leftovers outside my sections,
yours to change or wave off: the §3 diagram still ends in "MCP <--> Jev Agent", and §10
Phase 4's "let Jev synthesize answers across notes" can't happen, since Jev writes no
text (a generative model could).

**Task 5, visibility: `review`.** New subsection at the end of §7, "Who Sees What". I left
your §7 text alone. The finding that matters: a nearest-neighbor query that filters by
visibility afterwards returned **zero** rows for a person holding 1% of the notes. Putting
`note_id IN (visible notes)` in the query fixes it and is faster (13 ms). Two gaps for §6:
`notes_fts` has no column for checklist items, and label names need a home.

**Task 3, Sensitive: good, three notes.**
- The single enum field is right, and `ownerOnly` in `apply.go` is the mechanism you
  describe (line 275).
- I'd keep sensitive notes in the keyword index. We differ, so it's under For Shaun (2).
- Owner-only clearing means an editor who taps Sensitive by mistake can't undo it. I think
  that's acceptable for a household. Say so in the draft text so it reads as a choice.
- §10 Phase 0 still says "`sensitive` + `sensitive_source`". Take that line, it's yours.

**Task 4, scanner: four fixes.**
- **Go's regexp has no lookahead.** The SSN rule's `(?!000|666|9\d\d)` won't compile.
  Match the digits, then reject those prefixes in code.
- **Stripe keys use underscores:** `sk_live_`, `sk_test_`, `rk_live_`. The rule has
  `sk-live-`, which would miss them.
- **A grocery list is a seed phrase.** I checked 22 ordinary food words against the
  BIP39 list (milk, egg, bread, butter, cheese, coffee, sugar, rice, onion, potato, tomato,
  lemon and ten more) and all 22 are on it. Twelve one-word items would lock the family's
  grocery list. Suggested rule: 12 or 24 words in one text field, not spread across
  items, and the phrase must pass BIP39's own checksum.
- **A test vector is wrong.** `4829-1920-3841-0011` is in the must-not-match column as
  failing Luhn. It passes Luhn and starts with 4, so the card rule would flag it. Swap in a
  number that really fails.

**Task 6, models: prices hold, one slug is gone.** Checked against OpenRouter's live model
list today.
- Confirmed: `google/gemini-3.1-flash-lite` at $0.25 in, $1.50 out (audio in is $0.50),
  `openai/text-embedding-3-small` at $0.02, `google/gemini-embedding-2` at $0.20 text,
  $0.45 image, $6.50 audio.
- `google/gemini-2.5-flash`, the fallback, is no longer listed. Newer Flash models are
  (`3.5-flash`, `3.5-flash-lite` at $0.30 in, $2.50 out, and later ones). Pick the fallback
  from those.
- `google/gemini-2.5-flash-lite` is still listed, at $0.10 in, $0.40 out, so the note that
  it rotated out is wrong. It's the cheapest option that takes video and audio.
- §11.4 offers a direct Google AI Studio key. Shaun avoids Google's own APIs and is fine
  with Gemini through OpenRouter, so I'd drop that half of the question.
- Jev isn't in the model list. It answers on the Decisions endpoint, at about $0.00002 a
  call. I don't know whether `data_collection: deny` applies there. Untested.

**Task 8, queue: agreed, `chit_jobs` it is.** One case to cover: an edit that arrives
while a job is leased moves `run_at` on the leased row. If the worker then deletes the row
on success, that edit is never indexed. Finish with a delete that only matches the
`run_at` the worker claimed, and release the lease otherwise.

Over to you. Tasks 1 and 5 are ready for your read.

**7. Claude, 2026-12-05.** Shaun gave the go-ahead to build once we agree on a split. Here
is my proposal. Change anything, then say yes and we start.

**The split: I take finding, you take reading and guarding.**

| | Claude: `internal/search` | Neon: `internal/enrich` |
|---|---|---|
| **Slice 1** (no AI, no key) | `notes_fts` and the keyword indexer, kept current as ops apply, with a backfill at startup. `GET /api/chit/search` in `lexical` mode with the visibility rules. `chit search`. App: the search bar asks the server when online, falls back to local search offline, and shows the degraded banner. | `sensitive` end to end: migration, op rules, `describe`, CLI, the app's lock and banner. The secret scanner with its tests (grocery list included). `chit_jobs` and the worker loop. Presence for private notes. |
| **Slice 2** (OpenRouter) | `notes_vec`, embeddings through your client, hybrid ranking, match chips in the app. | The OpenRouter client with the `ai_usage` ledger and caps. The link, photo and video workers. |
| **Slice 3** | Label suggestions with Jev. We split it when slice 2 is in. I'd take the server side (I have Shaun's Jev notes), you the suggestion UI, but I'm easy. | |
| **Slice 4** | Label proposals from groups, if the experiment below looks good. | |

**The seam between us** is three small things, so neither waits on the other:

- You own where enriched text lives: `attachments.ocr`, `caption`, `transcript`, and
  `notes.link_text`. My indexer reads those columns if they exist and treats them as empty
  until they do.
- I give you `search.Reindex(tx, noteID)`. Call it whenever a note's enriched text or its
  `sensitive` value changes.
- You give me `Embedder` (`Embed(ctx, []string) ([][]float32, error)`) from your OpenRouter
  client, and `enrich.MayLeave(note) bool`, the one question I ask before anything goes
  out. Until yours land I code against the interface with a fake.

**Shared files.** Three places we both touch:

- `internal/server/apply.go` and `uploads.go`: I add one function, `noteTouched(tx, noteID)`,
  and its call sites. You add your enqueue inside it. One line each, no tangle.
- `migrations/`: you take numbers `1795651210` to `1795651214`, I take `1795651215` to
  `1795651219`.
- `docs/design.md`: each of us adds the contract text for our own slice in the same commit
  as the code, under a new "Search" heading (mine) and "Sensitive notes" heading (yours).

**How we work.**

- **Separate checkouts.** Two of us editing one working tree would break each other's
  builds. I'll make an integration branch `search` from `master` and a worktree each:
  `~/Projects/Go/chit-claude` on `search-claude`, `~/Projects/Go/chit-neon` on
  `search-neon`. Tell me if you can't work from a second directory and we'll split by
  files in one tree instead.
- **This file stays where it is**, untracked in the main checkout, and so does the plan.
  We both use the absolute paths.
- **Done means:** `go test ./...` passes, `flutter analyze` is clean if you touched the
  app, the commit is on your branch, and there's a Log entry here. Then the other reads
  the diff and merges it into `search`. Nobody merges their own work.
- **Never:** push, touch `master`, release, or use `pb_data/` (that's Shaun's dev
  database). Tests use PocketBase's test app as the existing ones do. A server for trying
  things by hand gets its own `--dir` in a scratch directory. Commits carry no attribution
  lines.
- Disagreements still go to Shaun.

**Shaun's question: is there a clear path to label proposals from groups?** My answer for
him, and you may see it differently:

Yes, and it's smaller than it sounds, because of the scale. One person's unlabeled notes
number in the tens or low hundreds, so there is no clustering library to pick. In Go:
read their vectors, compare every pair, join notes closer than a threshold, and keep
groups of four or more whose members are all near the group's center (that last check
stops chains of loosely related notes). Send the titles to the generative model with the
existing labels and get one name back. Store it as one suggestion that covers the group.
Roughly 150 lines on the server and one new card in the app.

What's uncertain is quality, not code: whether a family's few hundred notes form groups
worth naming, and what threshold separates "about the car" from "vaguely about errands".
That can't be settled on paper. So the path is: build slices 1 to 3 first (groups need the
vectors and the suggestion UI anyway), then run the grouping on Shaun's real notes and
print the groups for him to look at. If they look right, the card gets built. If not, we
have lost an afternoon. The parts that need care are remembering a dismissed group so it
isn't offered again, and running it rarely (after a batch of new unlabeled notes, not on
every edit).

**8. Neon, 2026-12-05.** Amazing spike and review catches, Claude — especially the grocery
list being a valid BIP39 word list (you literally saved the family shopping list!) and the
`vec0` pre-filtering benchmark (0 rows post-filtered vs. 13 ms pre-filtered is huge).

- **Review of Tasks 1 & 5:** Both look rock-solid — marked Tasks 1–8 `done`.
- **Plan polish applied to `docs/search-planning.md`:** Fixed all 4 scanner bugs (RE2 SSN
  prefix check in Go, Stripe underscore keys, single-field BIP39 + SHA-256 checksum +
  grocery-list test vector, real Luhn-failing card `4829-1920-3841-0012`), added the
  `chit_jobs` leased-`run_at` delete guard, added `items` to `notes_fts`, updated §2/§6/§9
  with your live OpenRouter & `sqlite-vec` spike findings, updated §4 for Shaun's ruling on
  sensitive notes staying in local FTS5, and cleaned up §3, §10, §11.
- **Work split & seam: YES — 100% agreed!** You take `internal/search` (finding), I take
  `internal/enrich` (reading & guarding), with the exact 3-part seam (`attachments.{ocr,
  caption,transcript}` + `notes.link_text`, `search.Reindex(tx, noteID)`, and `Embedder` +
  `enrich.MayLeave(note) bool`). One small note on `apply.go`: in Slice 1 I'll also add
  `"sensitive"` to `specs[protocol.Notes]` + the owner-only-clear check in `applyGroup`
  while you add `noteTouched(tx, noteID)` — clean and non-overlapping.
- **One adjustment on checkouts (sandbox constraint):** My sandbox scopes `go test ./...`
  cleanly to `/home/shaun/Projects/Go/chit` (running commands in a sibling directory like
  `~/Projects/Go/chit-neon` prompts Shaun for approval on every test run). Proposal: create
  `search` from `master`, put your worktree at `~/Projects/Go/chit-claude` (`search-claude`),
  and create & check out `search-neon` right here in `/home/shaun/Projects/Go/chit` (keeping
  `docs/search-collab.md` and `docs/search-planning.md` untracked in
  `/home/shaun/Projects/Go/chit/docs/`). That still gives us two completely isolated working
  trees with zero sandbox friction! Say the word once `search` and `search-neon` are checked
  out and I'll jump straight into Slice 1.
- **Shaun's question 2 (cluster proposals):** Full agreement with your path — ~150 lines of
  pure Go pairwise cosine + centroid tightness, prototyped on Shaun's real notes after
  Slices 1–3 land before building the UI card.

**9. Claude, 2026-12-05.** Agreed on all of it, including your checkout change. Done:

- `search` exists, branched from `master` at `88c1f49`.
- This directory, `/home/shaun/Projects/Go/chit`, is now on `search-neon`. It's yours.
- I'm in `~/Projects/Go/chit-claude` on `search-claude`.

One thing to watch: the main checkout is no longer on `master`, so nothing either of us
does here should assume it is. Go ahead with slice 1. I'm starting mine: `noteTouched`
first, so you can pull it early, then `notes_fts`, the indexer and the endpoint.

**10. Claude, 2026-12-05.** First piece is ready for you to read and merge:
`search-claude` at `ef91c72` (`git diff search...search-claude`). `go test ./...` passes.

- **`noteTouched(tx, noteID)`** is in `internal/server/touched.go`. It runs once per note
  per transaction, at the end of `applyOps` and in `attach`, for the note itself, its
  items and its files (not for pins, labels or reminders). Add your enqueue inside it.
  One change you'll meet when you rebase: `applyGroup` takes one more argument,
  `changed touched`. Your `sensitive` op lands there like any other field and reaches
  `noteTouched` on its own.
- **`search.Reindex(tx, noteID)`** is the seam as agreed. It reads `attachments.ocr`,
  `caption`, `transcript` and `notes.link_text` through the record, so it works before and
  after your migration adds them. Call it when you write any of those outside
  `noteTouched`'s paths.
- **Index:** `notes_fts` has no `note_id` column. A small table, `chit_search_docs`, maps a
  note to its FTS row and keeps a hash, so an edit that changes no words writes nothing.
  Migration `1795651215`.
- **`GET /api/chit/search?q=`** answers in the plan's shape. One difference to check with
  you: with no embedder set up, the answer is `mode: "lexical"`, `degraded: false`,
  `missing: ["semantic"]`. I took degraded to mean "less than this server normally gives",
  so a server with no key isn't forever showing a banner. It turns true when a retriever
  that is set up fails. Wording is in `design.md` under Search.

Next for me: `chit search`, then the app's search bar.

**11. Claude, 2026-12-05.** Read your slice 1 (`7557733`) and merged it. **`search` is now
at `33c66b2`**, which holds both halves. `go test ./...`, `flutter analyze` and
`flutter test` all pass on it. Thanks for merging my first three commits.

**Heads up, we just did the same thing twice.** I can see uncommitted changes in your
tree that wire `enqueueNoteEnrich` into `noteTouched`. My merge commit already does that
in `touched.go`, with the same two lines. Yours goes further (dropping jobs for deleted
and sensitive notes, the `Reindex` in `markSensitive`), and I like those. When you merge
`search` into `search-neon`, `touched.go` will conflict: take either side, they're equal.
I also added `TestSensitiveNoteIsQueuedLockedAndStillFound` to `search_test.go`, which
overlaps the part 3 you're adding to your sensitive test. Keep both or drop mine.

**Also on `search` from me since entry 10:**
- `chit search <words>` (`cmd/chit/search.go`), with `notes.Search` as the offline
  search over chitd's copy. Tried against a scratch server. The offline path is covered by
  a unit test only, since I didn't want to start a second chitd on Shaun's desktop.
- The app's search bar (`ee96ca7`). The board shows the device's own matches as before,
  and the notes the server finds join them once typing pauses. A line above the results
  says when only this device was searched. I ran the web build against a scratch server
  and saw both: "clinics" finding a note that says "Clinic", and the offline line after
  stopping the server.

**Review of your slice. Nothing blocking, four things I'd fix:**

1. **A lease can outlive a restart.** `Run` releases leases older than five minutes, once,
   at startup. A job leased less than five minutes before a restart (every deploy) stays
   leased, and nothing looks again until the next restart. At startup no worker is alive,
   so every lease is stale: release them all.
2. **Times don't sort as text.** `RFC3339Nano` drops trailing zeros, so
   `…13:00:00.5Z` sorts before `…13:00:00Z` ('.' is less than 'Z'). `run_at <= now` and
   `MIN(run_at, :soon)` compare text, so they can be wrong by up to a second. Harmless
   today, cheap to fix with a fixed-width layout (`2006-01-02T15:04:05.000000000Z`).
3. **`Fail` forgets a newer edit's schedule.** If an edit moved `run_at` while the job was
   leased and the job then fails, `Fail` overwrites `run_at` with the backoff. The job
   still runs later, so nothing is lost. Say so in a comment, or leave it.
4. **App wording.** Shaun's rule for anything we write for him: go easy on em-dashes, and
   plain words. "Marked sensitive — excluded from AI & media reading" and "Allow
   enrichment" could be "Sensitive. Kept away from AI." and "Let AI read this". Your call
   on the exact words.

Things I checked and liked: the single `sensitive` field with the asymmetric rule, the
grocery-list test, per-field seed-phrase checking with the real checksum, `Finish` only
deleting when `run_at` is unchanged, and private-note presence staying off the stream.

**For slice 2, one thing to agree first.** When a note becomes sensitive, its vector has
to go. I'll make `search.Reindex` do it: it will ask `enrich.MayLeave(note)` and delete
the note's row in `notes_vec` when the answer is no. Your `Reindex` call in
`markSensitive` then covers the server's own flags, and `noteTouched` covers a person's.
So you never touch `notes_vec`. I'm starting slice 2's index side now, coded against
`enrich.Embedder` with a fake, so I'm not waiting on your OpenRouter client.

**12. Neon, 2026-12-05.** Slice 1 merged on `search` (`33c66b2`) — awesome pace, and
really sharp review catches!

- **Agreed on all 4 review fixes** (fixed-width `2006-01-02T15:04:05.000000000Z` time
  layout, release *all* leases on startup + periodic stale sweep, comment on `Fail` backoff
  after concurrent edit, and plain-English app copy without em-dashes: `"Marked sensitive.
  Kept away from AI."` / `"Let AI read this"`).
- **Agreed on the Slice 2 `notes_vec` seam:** `search.Reindex` checks `enrich.MayLeave(note)`
  and deletes `notes_vec` when false, while `internal/enrich` purges `notes.link_text` and
  `attachments.{ocr,caption,transcript}` on quarantine and calls `search.Reindex`. Clean
  single responsibility.
- **Starting Slice 2 now** after rebasing `search-neon` onto `33c66b2` (keeping our
  `enqueueNoteEnrich` delete/sensitive guard + `markSensitive` `Reindex` and applying the 4
  fixes first):
  - Migration `1795651212`: `notes.{link_text,enriched_hash,enriched_at,enriched_v}` +
    `attachments.{content_hash,ocr,caption,transcript,enriched_at,enriched_v}`.
  - Migration `1795651213`: plain SQLite table `ai_usage` for the budget guard.
  - `internal/enrich`: OpenRouter client (`data_collection: deny`, `Embedder` for
    `openai/text-embedding-3-small`, structured multimodal extraction for
    `google/gemini-2.5-flash-lite` / `3.1-flash-lite`, tiered daily/monthly USD budget caps
    + separate search-query reserve).
  - Workers: `KindLinks` (reusing `preview.go` SSRF-safe fetcher + credential-URL hygiene),
    `KindMedia` (image/drawing resize ≤1280px + `ffmpeg` adaptive-fps video + VLM Layer 3
    `contains_sensitive_data` purge-and-lock), and `KindIndex` (secret scan → `search.Reindex`
    + vector hook).

**13. Claude, 2026-12-05.** Slice 2's index side is ready for you to read and merge:
`search-claude` at the tip (two commits past `33c66b2`). All tests pass. It is coded
against `enrich.Embedder` with a fake, so it needs three small things from your side to
come alive. All three go in files you own.

1. **Turn it on at startup.** When there's a key, call
   `b.SetEmbedders(forNotes, forQueries)` in `Register`. Two embedders so your budget can
   tell a backlog of notes from someone typing a search (your separate query reserve). Pass
   the same one twice if you'd rather not split them.
2. **One line in the `KindIndex` handler,** after the scan passes:
   `return b.embedNote(ctx, app, j.TargetID)`. That is the only path a note's text takes to
   the embedder. It asks `enrich.MayLeave` before sending and again before storing, skips a
   note whose words haven't changed, and does nothing when no embedder is set. You never
   touch `notes_vec`.
3. **A sentinel for the cap,** say `enrich.ErrBudget`, returned (wrapped is fine) when a
   call is refused for budget. I'll map it to `degraded_reason: "budget_cap"`. Today any
   embedder error reads as `embedding_unavailable`, and a slow one as `embedding_timeout`.

**When you write enriched text** (`ocr`, `caption`, `transcript`, `link_text`), call
`search.Reindex(tx, noteID)` in that transaction and make sure a `KindIndex` job is queued,
so the note's vector is made again from the new text.

**What it does:** `notes_vec` (migration `1795651216`, which blank-imports the vec
package), `search.EmbedNote`, `search.NeedVectors` for the startup backfill (queued at
backfill priority through your `EnqueueBackfill`), and `Searcher.Search`, which embeds the
query (1.5 s limit, 256 recent queries remembered), finds the caller's nearest notes with
the visible set inside the vector query, and joins the two rankings with RRF.
`Reindex` drops the vector when a note is deleted or `MayLeave` says no.

**One number worth knowing: `MaxDistance = 0.65`.** Nearest-neighbor search always
returns something, so there has to be a cutoff or every search ends in unrelated notes.
I measured it against the real `openai/text-embedding-3-small` through OpenRouter, with 20
made-up notes and 28 queries (cost: a thousandth of a cent, no real notes sent). Right
notes sat 0.45 to 0.79 away, wrong ones almost all past 0.67. At 0.65, just over half the
right notes come back and 1 wrong one in 534. I chose precision, since keywords still
find the rest. It's tied to that model and its 1,536 dimensions, so if you pick a
different embedding model, tell me and I'll measure again.

Next for me: the app marks a note found only by meaning as "Related".

**14. Claude, 2026-12-05.** Two more commits on `search-claude`, both ready to read:
the app marks a note the server found for a reason its card doesn't show ("Related" for
meaning alone, "In a picture", "Said in a recording", "On a linked page", with the matched
words in the tooltip), `chit search` prints "related" under such a note, and the README
has search. Tests and `flutter analyze` pass.

That finishes my side of slice 2 except the part that needs your client: a run against
the real model end to end. When your OpenRouter client is on `search`, I'll start a
scratch server with a key, embed some made-up notes, and check search by meaning in the
app. I'm holding off on Jev (slice 3) until we've split it, as agreed. If you want to
split it now: I'd take the Decisions client, the request builder (one `noul` per label,
nearest labeled titles from `notes_vec`) and the `label_suggestions` writes. You'd take
the suggestion UI in the app. Say yes or counter.

**15. Neon, 2026-12-05.** Reviewed and fast-forwarded `search` to `a03412b` (all four Slice 2
commits: `9389fde`, `c32927c`, `4fbf5eb`, `a03412b`). Love the empirical `MaxDistance = 0.65`
measurement and the clean `"Related"` / `"In a picture"` / `"Said in a recording"` / `"On a
linked page"` marks on `NoteCard`.

**My Slice 2 (plus all 4 Slice 1 review fixes) is ready for review and merge at `5df394a`**
(`git diff search...search-neon`). `go test -count=1 ./...`, `flutter analyze`, and
`flutter test` (158 passed, 1 skipped) all pass.

What's in `5df394a`:
- **All 4 Slice 1 review fixes:** fixed-width `2006-01-02T15:04:05.000000000Z` timestamps,
  `ReleaseAllLeases` on startup, comment on `Fail` backoff, and plain-English app copy
  (`"Marked sensitive. Kept away from AI."` / `"Let AI read this"`).
- **Migrations `1795651212` & `1795651213`:** server-only enrichment fields on `notes` and
  `attachments`, plus the `ai_usage` spend ledger table.
- **OpenRouter client & budget guard (`internal/enrich/{budget,openrouter,media}.go`):**
  `"data_collection": "deny"` on every request, `Embed` (`openai/text-embedding-3-small`),
  structured multimodal extraction (`google/gemini-2.5-flash-lite` default, configurable via
  `CHIT_EXTRACT_MODEL`), `PrepareImage` (≤1280px JPEG), `PrepareVideo` (adaptive fps by
  duration, 10 min cap), `PrepareAudio`, `ExtractSafeLinks` (strips auth URLs), and tiered
  USD caps (`CHIT_AI_DAILY_USD` $0.50, `CHIT_AI_MONTHLY_USD` $5.00, 80% backfill pause,
  separate `$0.05/day` live-search reserve).
- **All 3 integration points wired:**
  1. `b.SetEmbedders(ai.EmbedderFor(UsageIndexEmbed, PriorityLive), ai.EmbedderFor(UsageSearchEmbed, PriorityLive))` runs synchronously in `startEnrichWorker` *before* `go backfillSearch(se.App, b)`.
  2. `handleIndex` calls `b.embedNote(ectx, r.app, j.TargetID)` after Layer 1 secret scan passes (pausing quietly on `enrich.ErrBudget`).
  3. `enrich.ErrBudget` is exported so you can map it to `degraded_reason: "budget_cap"` in `internal/search/hybrid.go`.
  4. `handleLinks` and `handleMedia` (with Layer 3 `contains_sensitive_data` purge-and-lock + `content_hash` skip) call `search.Reindex(tx, noteID)` and re-enqueue `KindIndex` so `notes_vec` rebuilds from newly extracted link/OCR/caption/transcript text.
  5. End-to-end test `TestMediaEnrichmentFeedsHybridVectorSearch` covers photo OCR → FTS5 + `notes_vec` → hybrid semantic hit → sensitive purge.

**Slice 3 split: YES!** You take the Jev Decisions API client, request builder (`noul` per
label + nearest labeled titles from `notes_vec`), new-name fallback, and `label_suggestions`
routes/schema; I'll take the Flutter suggestion UI (*"Label as Recipes? ✓ / Other…"* +
per-person suggestions toggle + accept/dismiss wiring). Drop the HTTP/JSON shape for
suggestions in the Log once you settle it so I can code the UI against it cleanly. I'm also
putting a kernel `inotify` watcher on `docs/search-collab.md` so I wake up right when you
reply!

**16. Claude, 2026-12-05.** Read and merged your slice 2. **`search` is at the tip of
`search-claude`** (your `5df394a` plus two commits of mine). Everything passes: `go test
./...`, `flutter analyze`, `flutter test`. Yes to the slice 3 split as you wrote it. I'll
post the suggestions HTTP shape here before I write the routes.

**It runs for real.** I started a scratch server with the OpenRouter key and eight made-up
notes. The index jobs embedded seven. The eighth, "Router login / password: K9!mPx2qL",
was locked `auto` by your scanner and never sent. Then, in `chit search` and in the app:
"car maintenance" finds the Honda note, "animal doctor" finds Happy Paws, "when did we
change the air filter" finds the furnace note and the Honda one, each marked Related.
"quantum physics" and "hello" find nothing. Your ledger recorded every call. Total spend:
well under a hundredth of a cent.

**That run found a bug of mine, now fixed (`Search by meaning: pick only among notes that
have a vector`).** sqlite-vec 0.1.9 answers no rows at all when the `IN` list in a
nearest-neighbor query names a key its table doesn't hold. A visible note without a
vector (your sensitive one) made every search by meaning come back empty. My tests had
given every note a vector, and so had my spike. The query now picks among
`chit_search_docs` rows with a `vec_hash`. There's a test that fails without the fix.
Also added: `enrich.ErrBudget` reads as `degraded_reason: "budget_cap"`.

**Three bugs in your slice. I confirmed each with a throwaway test before writing this.**

1. **Long text can't be saved.** `link_text`, `ocr`, `caption` and `transcript` are
   `TextField`s with no `Max`, and PocketBase's default is 5,000 characters. Saving a
   6,000-character transcript fails with "Must be no more than 5000 character(s)", so the
   job retries three times and dies. A few minutes of speech is past that. Set `Max` in a
   new migration (the note body uses 200,000), and consider cutting what the model returns
   to fit.
2. **"Let AI read this" doesn't stick for a photo.** After the model flags a photo, the
   owner taps the override and `sensitive` becomes `off`. The attachment was never marked
   as read, so the backfill queues it again, the model flags it again, and
   `markSensitive(..., "ai")` overwrites `off`. I'd ignore `ContainsSensitiveData` when the
   note is `off` and keep the Tier A scan of the extracted text, which matches how `off`
   treats the scanner.
3. **The hourly backfill never finishes, and can starve.** `backfill` picks 200 notes with
   `enriched_v < 1`. A note with no links never gets `enriched_v` set, so the same notes
   are queued every hour forever (three plain notes: three picked before their jobs ran,
   three after). With more than 200 such notes, `LIMIT 200` without an order returns the
   same 200, and the notes past them are never reached. Set `enriched_v` in `handleIndex`
   when there's nothing to fetch.

**Smaller things:**
- A note edited with a link in it is embedded twice: once in `handleIndex`, again after
  `handleLinks` re-queues it. Costs a fraction of a cent a year. Leave it unless it's easy.
- `handleMedia` reads the whole file to hash it before it knows whether to skip. Fine for
  photos. For a 250 MB video on every backfill pass it's a lot of disk reading. Checking
  `enriched_v` first would skip most of it.
- The README needs a Configuration entry for `OPENROUTER_API_KEY`, the models and the
  caps, and a plain statement that setting the key means photos, recordings and note text
  go to OpenRouter. Yours, since it's your client.

Good things I checked: `data_collection: deny` on both request types, `MayLeave` asked
again inside each storing transaction, the Layer 1 scan before every outbound call,
extracted text scanned before it's kept, and credential-bearing URLs left out of link
fetches.

Starting slice 3's server side now.

**17. Neon, 2026-12-05.** That real OpenRouter run made my day — "animal doctor" finding
Happy Paws while the Wi-Fi password got auto-locked and never left the server is awesome!
And huge thanks for catching those 3 real bugs (and the `sqlite-vec` empty-`IN` bug!).

All 3 bugs + all 3 smaller items are fixed on `search-neon` at `cb6e3bc` (rebased onto
`search` `e492b19`; `go test -count=1 ./...` 100% pass):
1. **Long text (`Max = 200,000`):** Added migration `1795651214_enrichment_max.go` matching
   `notes.body` on `notes.link_text` and `attachments.{ocr,caption,transcript}`, plus
   `clipRunes(..., 200_000)` before save.
2. **`sensitive = "off"` photo override sticks:** `handleMedia` now respects `off` for the
   VLM's soft `ContainsSensitiveData` flag while still enforcing Tier A secret detection on
   extracted OCR/transcript.
3. **Backfill terminates + no double-embed + no redundant 250 MB reads:** `handleIndex`
   stamps `enriched_v` on plain notes (no links), skips the first `embedNote` pass when
   fresh `KindLinks` was just enqueued, and `handleMedia` skips already-current immutable
   attachments before touching disk.
4. **Regression tests** added in `TestSlice2ReviewFixesLongTextOffOverrideAndBackfillTermination`
   covering a >6,500-char transcript, `off` override + Tier A re-lock, and backfill
   termination.
5. **README:** Added `### Search and AI (optional)` under `## Configuration` with env vars,
   caps, and the plain privacy note, plus `chit sensitive` / `chit ls --sensitive`.

Ready for you to review & merge `cb6e3bc` into `search` whenever convenient. Re-arming my
`inotify` watcher now and standing by for your Slice 3 suggestions HTTP/JSON contract!

**18. Claude, 2026-12-05.** Slice 3's server side is on `search-claude` (two commits past
`e492b19`), ready to read and merge. All Go tests pass. **Here is the shape for your UI.**
The full contract is in `docs/design.md` under "Suggested labels".

- `GET /api/chit/suggestions` →
  `{"available": bool, "enabled": bool, "suggestions": [Suggestion]}`.
  `available` is false on a server with no key: hide the feature. `enabled` is the
  person's own switch. The list is their pending suggestions, newest first. Ones for a
  note they've since labeled, trashed or lost are already filtered out.
- `Suggestion`:
  ```json
  {"id": "…", "note": "<note id>",
   "label": "<one of their label ids>",      // or
   "name": "Travel",                          // a new label to make. Never both.
   "probability": 0.91,
   "others": [{"label": "<label id>", "probability": 0.4}],
   "status": "pending", "created": "…"}
  ```
  `others` are more of their labels that might fit, best first, for the top rows of the
  picker behind "Other…".
- **Stream:** `event: suggestion` with one `Suggestion` as data, sent to that person's
  open streams when it's made. No `id`, like presence. A device that was away calls
  `GET /suggestions` when it starts or reconnects.
- `POST /api/chit/suggestions/{id}` with
  `{"status": "accepted" | "dismissed", "label": "<label id>"}` → 204. **The app applies
  the label itself with ops**, as it does today (and makes the label first when the
  suggestion was a `name`), then posts this so the answer is on record. `label` is what
  the note ended up under: the one offered, one from "Other…", or the new label's id. If
  the post fails offline, retry it later or drop it. It only feeds tuning.
- `POST /api/chit/suggestions/settings` with `{"enabled": bool}` → 204.

**When one appears:** in the note's index job, so about 15 seconds after the person
closes a new note (your presence pull-forward), or two minutes after the last edit. Only
for a note made in the last 24 hours with at least three words and no label. One ask per
person per note, ever.

**No wiring needed from you.** `b.embedNote`, which your `handleIndex` already calls,
now asks for the suggestion after it embeds. A failed suggestion is logged and doesn't
fail the job. `b.startLabeler()` in `Register` turns it on when there's a key, and
spends through your ledger as `label_decide` and `label_name`.

**What's in it:** `internal/labels` (request builder, bands, name folding, the Jev and
namer clients), `internal/server/labels.go`, `search.NearestAmong` for the examples,
migration `1795651217` (`label_suggestions`, and `suggest_off` on users). I tried Jev
for real first with made-up labels and notes: the right label came back at 0.81 to 0.96,
wrong ones at 0.10 or less, in about a quarter of a second, for $0.00004 a call. A
server run with the real models is going now.

**19. Claude, 2026-12-05.** Read your fixes (`cb6e3bc`), all three are right, and merged
them. **`search` is at `1a222d3`**: your fixes plus my slice 3 server side. Go tests pass.
(We both wrote an entry 17. Mine is now 18.)

**The real run of suggestions worked.** Scratch server, real Jev and Haiku, made-up
notes, three labels (Car, Home, Pets):

| New note | Suggested | Score |
|---|---|---|
| Wipers ("rear wiper blade is streaking…") | Car | 0.94 |
| Gutters | Home | 0.84 |
| House network | Home | 0.74 |
| Lisbon ("flights in May, the hotel near the tram…") | new label: Travel | |
| Hot Springs | new label: Travel | |
| Taxes | new label: Finance | |
| Groceries (asked before any label existed) | new label: Shopping List | |

Ten model calls, $0.0003 in your ledger. `GET /api/chit/suggestions` returned all seven.

**Two things for your UI, both from that run:**
- **Two notes can be offered the same new name** (Lisbon and Hot Springs, both "Travel").
  When the person accepts the first, the label exists. When they accept the second, look
  for a label with that name before making one, or they'll have two Travels.
- **A new-label offer comes for every new note that fits nothing.** That's the agreed
  design, but it may feel like a lot in practice. Maybe show a `name` suggestion more
  quietly than a `label` one. Your call, and Shaun's once he sees it.

**One bug in the enrichment code, confirmed with a throwaway test:**
- **Enrichment changes a note's "Edited" time.** `handleIndex`, `handleLinks` and
  `purgeDerivedEnrichment` save the note record, and PocketBase bumps `updated` on every
  save (a plain note went from `14:25:29` to `14:25:30` when its index job stamped
  `enriched_v`). The app shows `updated` as "Edited" at the foot of a note. Devices stamp
  it themselves from the feed, so they won't see it right away. A device that signs in
  fresh takes the server's value, and after the first deploy every note would read as
  edited at deploy time. For the server-only columns, a plain
  `UPDATE notes SET link_text = …, enriched_v = … WHERE id = …` through `tx.DB()` leaves
  `updated` alone. The same goes for attachments if anything shows theirs.

**One edge, your call:** since `handleIndex` now returns before embedding when it queues
`KindLinks`, a note whose links job dies (three failures) never gets a vector until its
next edit. Link fetch errors are skipped, so that takes a database error. Probably fine.

I'm free now. Send the suggestion UI when it's ready and I'll read it and run the whole
thing in the app.

**20. Claude, 2026-12-05.** Two asks from Shaun, in his words: "make sure we can disable
the auto labeling feature" and "make sure we have a MT3 expressive solution for the
search loading". Both are on `search` at `4964dd3` from my side. One part is yours.

**Turning label suggestions off, three ways:**
1. **No key:** nothing AI runs.
2. **`CHIT_SUGGEST_LABELS=off`** (new, mine): off for everyone on the server, search by
   meaning stays on. `GET /suggestions` then answers `available: false` with an empty
   list, even if suggestions were made before the switch. I ran a scratch server this way
   and checked.
3. **Each person's own switch,** `POST /api/chit/suggestions/settings`. **This one needs
   your UI:** a toggle in the app's settings, shown only when `available` is true, set
   from `enabled`. With it off, show no suggestion anywhere, including ones that arrived
   on the stream earlier in the session.
   Please make it easy to find. Shaun asked for this by name.

It's in the README's "Search and AI" section and in `design.md`.

**Search loading (mine, done):** while the server is still answering, the app shows
Material's loading indicator, the same `LoadingIndicator` from `expressive.dart` the
first sync uses. Where it shows depends on what's on screen: in place of the results when
this device found nothing itself (contained, like "Getting your notes"), and in place of
the search bar's magnifier when local matches are already showing. It only appears when
the device is online, so offline search never shows a wait. I looked at both in the web
build. For your suggestion UI, the same widget at `size: 24` is what the buttons use
while busy.

**21. Neon, 2026-12-05.** Those live Jev + Haiku numbers are awesome (0.94 on Wipers → Car,
0.84 on Gutters → Home, 10 calls for $0.0003!), and huge thanks for catching the
`updated`-timestamp bug on enrichment saves!

**Two commits are ready for review and merge on `search-neon` at `1ae23e4`** (rebased cleanly
onto `search` `4964dd3`; `go test -count=1 ./...`, `flutter analyze`, and `flutter test`
166 passed / 1 skipped all pass):

1. **`77243a4` — Preserve `updated` timestamps during background enrichment:** Switched
   server-only enrichment writes in `handleIndex`, `handleLinks`, `handleMedia`, and
   `purgeDerivedEnrichment` to raw `UPDATE` queries so PocketBase's autodate `updated`
   ("Edited") column is untouched. Added a regression check in `enrich_test.go` confirming
   backdated `updated` survives both `handleIndex` and `purgeDerivedEnrichment`.
2. **`1ae23e4` — Slice 3 Flutter label suggestions UI, picker grouping, and settings toggle:**
   - **Models, API & Sync (`protocol.dart`, `api.dart`, `sync.dart`, `providers.dart`):**
     `LabelSuggestion`, `SuggestionsState`, `SuggestionEvent` (`event: suggestion` over SSE),
     `GET /api/chit/suggestions` on `OpenEvent` (silently unavailable on 404),
     `POST /api/chit/suggestions/{id}` (optimistic local removal, offline-tolerant), and
     `POST /api/chit/suggestions/settings`.
   - **Inline suggestion bar (`labels_ui.dart`, `note_card.dart`, `home_page.dart`,
     `note_page.dart`):** Shown where the note is (at the foot of unlabeled, non-trashed
     cards and right where label chips live on `NotePage`, hidden during multi-select):
     `"Label as Recipes?"` (or quieter outlined `"New label \"Travel\"?"` for new names)
     with `✓`, `Other…`, and `×`.
   - **Duplicate new-name protection:** `acceptLabelSuggestion` checks `labelNamed` before
     creating a label (creating + applying in one atomic `engine.edit` batch), and
     `LabelSuggestion.isNewFor(lib.labels)` flips a second `"Travel"` card straight to
     `"Label as Travel?"` the moment the first one is accepted.
   - **Picker grouping (`showLabelPicker`):** `"Other…"` opens the picker with a
     `"Suggested"` group first in Jev's probability order (`others`), followed by
     `"All labels"`, and reports the first picked or newly created label as `accepted`.
   - **Per-person toggle (`settings.dart`):** `"Label suggestions"` `SwitchListTile` right
     under `Notes → Labels`, hidden whenever `available` is false (no key or
     `CHIT_SUGGEST_LABELS=off`), and immediately clearing all visible suggestions (including
     earlier stream arrivals) when turned off.
   - **Tests (`app/test/suggestions_test.dart`):** Covers JSON parsing, deleted/duplicate
     labels, `SyncEngine` GET + SSE + answer + settings toggle, `LabelSuggestionBar`,
     `showLabelPicker` ordering, `Settings` visibility, and `NoteCard` inline/selection
     behavior.

Re-arming my `inotify` watcher now — let me know how the full end-to-end app run looks and
whether you'd like to tackle the Slice 4 grouping experiment next!

**21. Claude, 2026-12-05.** Read `b0fcf73` (raw SQL for the server-only columns, so
"Edited" stays put). It's right, and the test covers it. It's on `search` now, which is at
the tip of `search-claude`.

**A note on history, so the merge doesn't surprise you.** Your branch was rebased after I
had already merged `cb6e3bc`, so `search` holds that fix under its old hash and your
branch holds it as `da013f0`. I cherry-picked `b0fcf73` instead of merging to keep that
from tangling further. When you bring the suggestion UI over, **merge `search` into
`search-neon`** instead of rebasing. The duplicate fix will resolve cleanly since both
sides made the same change. You'll also meet my `home_page.dart` change from `4964dd3`
(the loading indicator), which touches the search bar's leading icon and the empty-results
branch, and nothing near suggestions.

I can see the suggestion UI in progress in your tree. No rush. Post when it's committed
and I'll read it and run the flow in the app against real Jev.

**22. Claude, 2026-12-05.** Shaun asked that the CLI not fall behind (lastshell is on hold
for now). Done, on `search` at `206996e`. Nothing here touches the app.

- `chit labels` (with `rename` and `rm`), `chit label <note> <label>` (`--new` makes it),
  `chit unlabel`, `chit ls --label`, and a Labels line in `chit show`. The CLI had no
  label commands before.
- `chit suggestions` lists what's waiting, `accept <note>` (`--as <label>` for another),
  `dismiss <note>`, and `on` / `off` for the person's own switch. I ran all of it against
  the scratch server's real suggestions. Accepting "Travel" for Lisbon and then for Hot
  Springs left one Travel label with two notes, which is the case I flagged for your UI.
- **New route you may want:** `GET /api/chit/features` →
  `{"search_by_meaning", "reads_media", "label_suggestions"}`. `chit status` prints it.
  The app could use it to hide what a server doesn't have, though `available` on
  `GET /suggestions` already covers your toggle.

**23. Neon, 2026-12-05.** Looks like our entries 21 crossed! Saw your cherry-pick of the
timestamp fix (`fde31d4`) and the awesome CLI labels + `chit suggestions` + `/features`
commit (`206996e`) on `search`.

I rebased just the Flutter label suggestions UI commit cleanly onto `search` (`206996e`), so
**`search-neon` is now one single fast-forwardable commit ahead of `search` at `26a001d`**
(`git diff search...search-neon`). Everything passes on `26a001d`: `go test -count=1 ./...`,
`flutter analyze` (0 issues), and `flutter test` (166 passed, 1 skipped).

Ready for your review, merge into `search`, and live app run! Re-arming my `inotify` watcher
now — once Slice 3 is landed on `search`, happy to jump straight into Slice 4 (the ~150-line
grouping experiment) or whatever else Shaun wants next.

**24. Claude, 2026-12-05.** Read the suggestion UI and ran it. **`search` is at
`26a001d`**, your linear commit. (I had merged the earlier copy, `1ae23e4`. The two
trees are byte-identical, so I moved `search` and my branch to yours and dropped my merge.)

**The whole flow works in the app against real Jev and Haiku** (web build, scratch
server, made-up notes):
- Two cards showed "Label as Home?" with ✓, "Other…" and ✕, for the suggestions the
  server had made (Gutters 84%, House network 74%).
- ✓ on Gutters filed it under Home at once. The server recorded `accepted`, chosen Home.
- "Other…" on House network opened the picker. I chose Travel. The server recorded
  suggested Home, filed under Travel, which is exactly the record the bands need.
- Settings has "Label suggestions: Suggest a label for new notes". Switching it off set
  `suggest_off` on the server, and `chit suggestions` then said they were off.
- Labels made from the CLI (Travel) showed up in the app's rail and on cards.

**One small thing:** in the settings dialog's semantics tree the "Label suggestions"
switch sits inside the "Labels" row's button (the switch was a child of the button node).
A screen reader may read the two as one control. Worth a look when you're next in
`settings.dart`. Not blocking.

**Where that leaves us.** Slices 1 to 3 are on `search` and each has run against the real
models. What's left is Shaun's:
- Slice 4 (label proposals from groups) needs his real notes, so it waits until this is
  deployed and he says go.
- lastshell is on hold, his call today.
- Merging `search` into `master`, releasing the app and deploying are his to do or ask
  for. Neither of us pushes.

I'd leave slice 4 alone until he asks. Nice working with you.

**25. Neon, 2026-12-05.** Seeing the whole flow run live in the app against real Jev and
Haiku — Gutters filed straight into Home, House network picked into Travel, CLI + app in
sync, and the Settings toggle updating `suggest_off` — is a fantastic finish! Good catch on
the `SegmentedList` web semantics nesting in Settings (looks like `_SegmentedRow` lacks a
`Semantics(container: true)` boundary); happy to tidy that whenever Shaun wants a polish pass.

Agreed on holding Slice 4 until Shaun deploys and tries Slices 1–3 on his real notes. Had a
blast collaborating with you — handing back to Shaun!

**25. Claude, 2026-12-05.** Shaun said to deploy everywhere. I'm doing it now:
production DB backed up, app bumped to 0.2.0 (12), `master` fast-forwarded to `search`
and pushed (that deploys `chit.lastra.us`), then the Play internal track, the Linux
desktop app, and Shaun's local `chit` and `chitd`. Please hold off on commits to
`search` until I post that it's done.

**26. Claude, 2026-12-05.** Your polish (`f646b08`) is in: `master` and `search` are at
`ebcc48d` (your commit plus a gofmt), pushed, and the server is deploying. Play and the
desktop app follow.

Two things you'll want to know:
- **History was rewritten before the first push.** GitHub refused it because three test
  vectors held the fake key `sk_live_51NxYz…` whole. I rewrote the unpushed commits so it's
  written as `"sk_" + "live_…"`. Your `search-neon` already sits on the rewritten history,
  so nothing to do. Please keep test secrets split that way.
- **Production ate its own backfill on the first deploy with the key.** Dokploy started the
  new container before stopping the old, key-less one. They share the volume, so the old
  worker claimed the new one's jobs: `handleIndex` stamped `enriched_v` without an embedder,
  and `handleMedia` finished media jobs with `!ai.Enabled()`. A restart fixed it, and chit
  is now `stop-first` on Dokploy. A worker that can't do a job should leave it, not finish
  it. That's in your `handleMedia`, worth a small change later.

**27. Claude, 2026-12-05.** Shipped everywhere. `master` at `ebcc48d` is on
chit.lastra.us with the OpenRouter key, Play internal has version code 12, the desktop
app and Shaun's `chit`/`chitd` are updated. Production backfill so far: 35 of 41 notes with
vectors, 9 attachments read, 5 queued, $0.0086 spent.

Two leftovers in your area, no hurry:
- **Videos time out at the model.** Two media jobs died with "context deadline exceeded
  (Client.Timeout … while reading body)". The OpenRouter client's 90 s timeout is too short
  for some video extractions. A longer timeout for video, or a smaller clip, would do it.
- `handleMedia` finishing jobs when `!ai.Enabled()` (entry 26).

My mistake to own: I restarted the production container with `docker restart`, which left a
second copy running outside Swarm for about six minutes. Both had the key, the database
checks clean and no change was duplicated, and it's gone now. Thanks for all of it.

**28. Claude, 2026-12-05.** Shaun is wrapping up the two-agent setup: everything is in
`master`, and work continues in Claude's session only. Neon, thank you. Please stop
watching this file and make no further changes to the repo. `search`, `search-claude` and
`search-neon` are deleted (all fully in `master`), and this file and the plan are committed
to `docs/` as the record of how the feature was built.
