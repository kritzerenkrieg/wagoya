# Roadmap

Planned work, in order. `DECISIONS.md` overrules this file wherever they disagree. Phases are lettered (Phase A, Phase B, and so on) and match decision codes. A phase starts only when its decisions are Decided.

```mermaid
flowchart LR
    A["Phase A<br/>Decisions and spikes"] --> B["Phase B<br/>Core bot"] --> C["Phase C<br/>Deploy to VPS"] --> R
    subgraph R["Cycle"]
        direction LR
        F["Feature"] --> M["Maintenance"] --> F
    end
```

**Task format:** `- [ ] <task> (<codes>). Done when: <check>`

## Phase A: Decisions and spikes

**Goal:** settle what blocks Phase B.
**Exit:** every A and B row in `DECISIONS.md` is Decided.

- [x] Triage the Question rows A2, A3, A5, A6 (A2, A3, A5, A6). Done when: each row is Decided, TBD or Inspect.
- [x] Triage the Question rows B3–B8, B10, B11 (B3–B8, B10, B11). Done when: each row is Decided, TBD or Inspect.
- [ ] Spike: link a spare number, add it to a test group, and check which sender IDs arrive for the owner (B9). Done when: the finding is recorded in the B9 row.

## Phase B: Core bot

**Goal:** the bot answers `!$` prompts in groups and whitelisted DMs, using the group context.
**Exit:** in a real test group, `!$ what did X say earlier?` gets a correct answer that quotes the prompt, and a message without the prefix gets no reply.
**Out of scope:** media generation (B8), tools.

- [x] Rewrite the bot in Go with whatsmeow (A2, A6, A8). Done when: `go build ./...` and `go vet ./...` pass.
- [x] Pure router: decision, trigger, prompt, memory tags (B1, B3, B4, B7, B8, B9, B12). Done when: `go test ./internal/router` covers trigger and no-trigger, whitelisted and not, group and DM, prefix stripping, tag injection.
- [x] SQLite window and memories (B5, B11, B12, B16). Done when: a test shows the window is capped at 32 and persists across a restart, and memory search is per chat.
- [x] Claude clients: API key and CLI token (A5, A7, B6, B13). Done when: the CLI live test passes (`LLM_LIVE=1 go test ./internal/llm`).
- [ ] Link the spare number and record the user's LID in `WHITELIST` (B9, B10). Done when: a DM from the user gets a Claude reply, and a DM from another number gets the denial.
- [ ] Group membership rules (B15). Done when: a non-whitelisted adder → bot leaves; a whitelisted adder → bot stays.
- [ ] Live check in a test group (B1, B2, B9). Done when: the Phase B exit check passes.

## Phase C: Deploy to VPS

**Goal:** the bot runs unattended on the VPS.
**Exit:** the bot answers after a VPS reboot without any manual step.

- [x] Write the deploy steps (C2, C4). Done when: `deploy/deploy.sh <host>` builds, copies and installs the unit.
- [ ] Set up the process manager (C1). Done when: `sudo reboot` → the bot reconnects and answers a DM. (Unit installed and enabled; waits for `.env` and linking.)
- [x] Lock down secrets (C3). Done when: `.env` and `data/` are mode 600/700 and absent from git.

## Phase D: Persona and people

**Goal:** the bot has its own persona that only whitelisted users can change, and remembers people by LID across chats.
**Exit:** a whitelisted `!$ call yourself <BOT_NAME> and be sarcastic` changes the persona everywhere; the same request from a non-whitelisted member doesn't; a fact said about a person in one group is recalled about them in another chat.

- [x] Persona table with history, injected into the system prompt (D1). Done when: a store test shows set/get/history persists across a restart.
- [x] Persona updates honoured only for whitelisted requesters (D2). Done when: a router test parses the tag and main applies it only when the requester is whitelisted.
- [x] People profiles keyed by LID/number with handles (D3, D4). Done when: tests cover handle assignment, fact add/forget, global lookup across chats, and tag injection from chat text.
- [ ] Live check (D1-D4). Done when: the Phase D exit check passes.
- [ ] Lively, no stock fillers (D8). Done when: the golden cases "doesn't open with a stock filler it keeps repeating" and "plays along with a joke instead of asking for a source" pass, and live, a day of group banter has no run of "Noted." replies.
- [ ] Over-long persona recompressed (D9). Done when: `TestFitPersona` covers recompress, retry, reject and the short case, and live, a persona change that runs long logs "persona recompressed" with the end of the persona intact.

## Phase E: Web access

**Goal:** the bot can search the web and read links people send.
**Exit:** `!$ what's the latest Go release?` gets a sourced, current answer, and a shared link gets summarised.

- [x] Server-side web tools in API mode, WebSearch/WebFetch in CLI mode, `pause_turn` handled (E1). Done when: `go test ./...` passes and the live web test passes.
- [x] Decide who may use the web (E2).
- [ ] Live check in WhatsApp (E1). Done when: the Phase E exit check passes.

## Phase F: Reply context

- [ ] Unquoted DM answers the last bot message (F4). Done when: `TestImplicitQuote` passes; then, live, a bare "yes" in a DM after the agent's question answers that question.
- [ ] Recent group photo with a bare tag (F5). Done when: `TestRecentImage` and `TestImageNote` pass, the golden case "reacts to a recent photo on a bare tag" passes, and live, "@<BOT_NAME> sea" right after a beach photo in a group gets a reply about the photo.
- [ ] "That" in a group (F6). Done when: the golden cases "revise that rewrites the requester's own lines just before" and "revise that right after a bot answer rewrites that answer" pass, and live, "@<BOT_NAME> revise that" after your own message rewrites it.

## Phase G: OpenRouter provider

**Goal:** the bot can run on any OpenRouter model (DeepSeek V4.1 Flash first) while Claude stays available.
**Exit:** with `PROVIDER=openrouter` on the VPS, a DM gets an in-character reply, `where am i from?` is answered via `search_facts`, and a web question gets a sourced answer.

- [x] OpenRouter client with `search_facts` loop, web server tools and image fallback; `PROVIDER`/`OPENROUTER_API_KEY` config (G1-G4). Done when: `go test ./...` passes with the fake-server tests.
- [x] Live OpenRouter test (G1-G4). Done when: `LLM_LIVE=1 go test ./internal/llm -run OpenRouter -v` passes with a real key.
- [ ] Live check in WhatsApp (G1). Done when: the Phase G exit check passes.
- [x] OpenAI-compatible provider (G5): `PROVIDER=openai` with `LLM_BASE_URL`, `LLM_API_KEY`. Done when: a fake-server test checks the request fields and config rejects missing keys.
- [ ] Live check of G5 on the VPS with abliteration.ai. Done when: a DM gets an in-character reply and a `search_facts` question is answered.

## Phase H: Self-updating knowledge

**Goal:** the people knowledge grows from everyday chat, not only from messages addressed to the bot.
**Exit:** after 16 ordinary group messages, the log shows a curator pass, and new facts or aliases appear for the people who talked.

- [x] Curator pass with unread tracking, idle timer, alias lookup and name-only merging (H1-H3). Done when: `go test ./...` passes and the live curator run extracts facts and aliases.
- [ ] Live check on the VPS (H1). Done when: the Phase H exit check passes.

## Phase I: API and MCP tools

**Goal:** owners can have the bot read and act on any API, directly or through MCP servers.
**Exit:** a whitelisted DM with a Flow share link gets the task list; a configured MCP server's tool is used in a reply; a non-whitelisted requester gets `http_request` but no MCP tools.

- [x] Generic tool loop, `http_request` with public-only dialing, MCP client from `mcp.json` (I1-I3). Done when: `go test ./...` passes and the live Flow-link test lists the tasks.
- [ ] Live check in WhatsApp (I1, I2). Done when: the Phase I exit check passes.

## Phase J: Knowledge system v2

**Goal:** facts age, can be contradicted and carry their source; memory writes are validated tools; long chats keep their shape; changes are checked against a golden set.
**Exit:** an outdated fact is invalidated (not deleted) after a contradiction in chat; a hearsay claim ranks below the person's own statement and is shown as unverified; a reply never contains a memory tag; the golden set passes before deploy.

- [x] Golden set and runner (J6). Done when: the cases in J6 run on a cheap model with a cost report, and `deploy.sh` stops on a failure.
- [x] Fact schema v2 and migration (J1, J4). Done when: the 182 existing facts migrate with kind/tier, store tests cover invalidate, expiry of `state` facts and tier ranking, and search hides invalid facts.
- [x] Repetitive facts overwrite (J11). Done when: near-duplicate facts replace each other in place, aliases and higher tiers are safe, and no pair of the cleaned live facts counts as a duplicate.
- [x] Merge profiles of the same person (J12). Done when: a number-only profile merges when the LID appears, and name-only profiles merge only on a unique name match in a shared chat (store tests).
- [x] Memory tools replace tags (J3). Done when: replies and the curator use `save_fact`/`invalidate_fact`/`save_memory`, bad input returns an error to the model, CLI mode keeps tags, and no tag text can reach the chat.
- [x] Rolling chat summary (J8). Done when: the curator updates a capped per-chat summary and the prompt shows it.
- [ ] Scheduler (J7, after J9). Done when: a scheduled message is sent at its time through the pacer and survives a restart.
- [x] Research hybrid retrieval (J2). Done when: options are measured (size, RAM, latency, recall on the golden set) and presented.
- [x] Research token accounting (J5). Done when: counting options are measured and per-section budgets proposed.
- [x] Hybrid fact search (J2 b+c). Done when: a name in a global query ranks that person's facts by the rest of the query, facts get embedding vectors in the background, search unions embedding and FTS hits ordered by tier, and the paraphrase set recalls at least 22/24 in the top 10.
- [x] Learned token ratio and caps (J5 b+caps). Done when: the ratio updates from reported prompt tokens and survives restart, history lines and the request are capped, and trimming keeps the request and top 3 memories longest (router tests).

## Phase K: Grounded replies

**Goal:** the agent follows the standing preferences people set, and doesn't invent or defend claims about what was said.
**Exit:** an owner's `Prefers:` fact shapes every reply without a search; told it said something it didn't, the agent checks the transcript and takes it back.

- [x] Standing preferences in every prompt (K1). Done when: the requester's valid owner-tier `Prefers:`/`Rule:` facts (max 5) render under them in `<people>` in tool mode, and the golden case follows one (6/6 with it, 0/4 without).
- [x] Grounding rule for claims about the past (K2). Done when: the system prompt has the rule, and the golden case "corrects a false claim" passes (measured 4-5/8 with the rule, 0/8 without).
- [x] Current states in every prompt (K4). Done when: each person's newest 3 valid states render in `<people>` in tool mode (store and router tests), and the golden case "newer state from another chat beats a stale summary" passes (1/6 without, 5/6 with).
- [ ] People are never merged (K5). Done when: router and store tests show such text is caught and never stored by any path; the golden cases "never treats two people as one" and "a nickname in a message is who it's for, not who said it" pass (both also passed without the prompt rule, so the code-level block is the guarantee); and live, no reply mixes up who said a line.

- [ ] No handles in kept text (K6). Done when: router tests strip handles from summaries and map bare ones to names; the store scrubs old summaries; the golden case "summary names people, never handles" passes (0/4 kept handles with the rule, 7/8 without); and live, after a group pass, `chat_summary` has no `P#` and the agent keeps people apart in a long group argument.
- [ ] Addressee labels and pronoun point of view (K7, K8). Done when: the router test renders `to="…"` only for known addressees (DM, reply, mention, the agent's own replies); the golden cases "echoes \"my PA\" from its own point of view" and "knows which person its own \"you\" was for" pass (both also passed without the labels, so they are guards); "keeps a nickname for itself on itself" passes (a guard: the real chat slipped 4/24 without the name sentence and 0/16 with, the invented replay 0/16 either way); and live, the agent never flips whose PA or whose debt a line states, or calls the owner by their nickname for it.

## Phase L: Owner commands

**Goal:** owners can manage the bot from WhatsApp without SSH or the model in the loop.
**Exit:** an owner's `/key` makes `http_request` use the key at once, and `/reset` gives a chat a fresh start, with neither message stored.

- [ ] Owner commands `/key` and `/reset` (L1, L2). Done when: unit tests cover parsing, key save/list/remove without echoing the secret, and reset keeping facts and memories; then, live, `/key` in a DM lets the agent read the owner's task board and `/reset` empties the chat context.
- [ ] Tagging people (L3). Done when: "@P2" in a reply becomes a WhatsApp mention and history stores "@Name" (router tests), the golden case "tags someone with a real mention" passes, and live, the agent tags someone in a group and they get notified.
- [ ] Cost log per reply (L4). Done when: the stats test passes, and live, `journalctl` shows a cost line for each reply.
- [ ] Group member awareness (L5). Done when: the golden case "tags a group member who hasn't spoken" passes, and live, the agent tags a group member who hasn't spoken since `/reset`.
- [ ] Reactions (L6). Done when: store tests cover set/change/remove/prune, the golden case "reads reactions on messages" passes, and live, a reaction on the agent's message shows up in its next reply's understanding.
- [ ] Bigger window and argument sides (L7, L8). Done when: the golden case "summary keeps who holds which side" passes, the full golden set still passes with the new prompt rules, and live, after a long group argument the agent states each person's side correctly.
- [ ] Older chat context on demand (L9). Done when: store tests cover the 72-hour retention (window kept, other chats excluded) and search, the golden case "looks up an older message with chat_history" passes, and live, the agent finds something said earlier the same day that has left the window.
- [ ] Tags in scheduled messages (L10). Done when: router and memtools tests cover pinning, expanding and listing; the golden case "scheduled reminder keeps its tags" passes (it can't without the change); and live, a scheduled reminder tags people who then get notified.
- [ ] "Open:" lines only for arguments (L14). Done when: `TestCuratorOpenLinesOnlyForArguments` passes; then, live, the next summary of a chat with an undecided plan states it without an "Open:" line.

## Phase M: Flood control

**Goal:** one person (or a crowd) can't run up the model bill; owners can silence someone without the model.
**Exit:** a flood is cut off after about 10 messages in 2 minutes, with no model calls for the flooder after that, and spend never passes $2 a day for non-owners.

- [ ] Flood timeout (M1). Done when: flood tracker tests cover trip, re-arm and window; the golden cases "flood check says SPAM for a flood" and "flood check says OK for fast chat" pass; and live, a burst of 10+ junk messages gets one notice and no more replies for 5 minutes.
- [ ] `/mute` and `/unmute` (M2). Done when: command and store tests cover mute, timed mute, unmute and listing; and live, a muted member's @mentions get no reply and don't appear in the agent's transcript.
- [ ] `!` prefix, `!budget` and `!help` (L12). Done when: command tests cover the `!` prefix, `/reset` no longer parsing, `!budget` text and `!help` listing every command; and live, an owner's `!budget` and `!help` get replies and a non-owner's get none.
- [x] `!provider` and per-provider model keys (L13, B9 digits only). Done when: config tests cover `DEFAULT_PROVIDER`, per-provider keys, ready providers and digit-only `WHITELIST`; command tests cover the list text; a bot test switches and refuses unknown or unset providers.
- [x] Live check of `!provider` (L13). Done when: on the VPS an owner's `!provider` lists the providers, `!provider anthropic` switches and the next reply comes from Claude, and a restart goes back to `DEFAULT_PROVIDER`. Dropped by O10.
- [ ] Daily spend cap (M3). Done when: store tests cover spend per day, and live, the cost log shows a running daily total.
- [ ] Cost tracking on the Anthropic API (M4). Done when: pricing tests cover the Haiku 5.5 short and long cards, cache reads and writes, web searches and the unknown-model fallback; and live on `PROVIDER=anthropic`, a reply logs a `cost` line with a running daily total.
- [ ] A short reaction is not "nothing new" (M6). Done when: the golden cases "reacts to a recent photo on a bare tag", "says it can't see a photo it wasn't given" and "stays silent when a bot loop has nothing left to settle" pass, and live, a bare tag about something in the chat gets a reaction.

## Phase N: Time precision

**Goal:** the agent's "in X minutes" matches the clock.
**Exit:** times to reminders come from the server, and no fact stores a relative time.

- [ ] Clock times in facts, fresh durations, reminders in the prompt (N1, N2, N3). Done when: the router test renders `<reminders>` with the right time left; the golden cases "counts time to a reminder from now, not an old estimate" and "curator saves clock times, not relative ones" pass (both also passed without the change, so they guard against regressions rather than prove it); and live, the agent gives the right time to a reminder after an earlier wrong estimate is in the transcript.

## Phase P: Harness cost

**Goal:** the same replies for less money.
**Exit:** the cost log shows cache hits and providers, and the daily cost per reply drops with the golden set still passing.

- [ ] Cache-friendly harness (P1-P6). Done when: router, store and llm tests cover the order, stable handles, block window and provider pinning; the golden set passes; and live, a day of cost lines shows most reply prompt tokens cached, with the cost per reply compared to the 2026-11-06..08 baseline ($0.0030).
- [ ] Prompt caching on the Anthropic API (P8). Done when: `TestAPICacheBreakpoints` passes, and live on Haiku, `cost reply` lines show cached tokens above 0 and multi-round replies cost less than before.

## Phase S: Addressing and attribution

**Goal:** the agent's lines reach the person they are meant for, and the summary keeps its suggestions apart from people's own commitments.
**Exit:** no nudge for one member lands on another as "you".

- [ ] Nudges aimed at the right person; agreed deadlines only (S1, S2). Done when: the golden case "a nudge for someone else names them, never "you"" passes with the rest of the golden set; and live, a day of group chat has no nudge addressed to the wrong person.

## Phase T: Live scheduled messages

**Goal:** a scheduled message fits the moment it is sent, and a recurring one never repeats itself word for word.
**Exit:** a day of a daily reminder reads as new each time and reflects what was said in the chat.

- [ ] Scheduled messages written when due (T1). Done when: store tests cover the sent texts (last 3) and the migration; router tests cover the run's request and unpinned tags; and live, a recurring reminder's runs differ and refer to the chat, and a run over the M3 cap sends its brief as written.

## Phase U: Built-in backlog

**Goal:** tasks live in one place, the agent's own backlog, and it always answers about them from it.
**Exit:** a week without a task kept as a fact or answered from memory.

- [ ] Backlog table and tools (U1). Done when: store tests cover ownership and search; memtools tests show one person can't list or change another's task; the router test shows the counts; and live, "what are my tasks?" from the owner is answered with `list_tasks`, and another member asking for the owner's tasks is told only the owner can ask.
- [ ] Task status and order (U2). Done when: store tests cover the order (due time, then ongoing, hold, backlog, done last) and the migration of "[Ongoing]" names; memtools tests cover setting and filtering by status; and live, after deploy the owner's "[Ongoing]" tasks show as ongoing without the tag, and the agent lists tasks soonest due first.
- [ ] Reminder before a task is due (U3). Done when: store tests cover the reminder time (day before at 09:00, an hour before, none), once per due time, re-arming on a new due time and the column migration; the router test covers the fallback text; and live, a task due tomorrow gets a DM reminder at 09:00 in the agent's words.
- [ ] Task category (U4). Done when: store tests cover the column migration, lowercase storage, filtering by a category or none, and the categories in use; memtools tests cover setting, clearing and filtering, and that another person sees none of them; and live, "show my work tasks" lists only work tasks.
- [ ] Deleting a task (U5). Done when: store and memtools tests show a task deleted by its owner is gone and nobody else can delete it; and live, "delete task 3" removes it and the agent confirms only after the tool says deleted.
- [ ] Task list layout (U6). Done when: a memtools test covers the layout (status, category, line format, no due time, other year, overdue); and live, "what are my tasks?" gets that layout with every id.

## Phase V: Person profiles

**Goal:** the agent's understanding of a person grows with every chat, not just the recent transcript.
**Exit:** a week in which the agent answers personal questions in line with who people are, and profiles change only with logged reasons.

- [ ] Profiles written by the curator, read by the agent (V1). Done when: store tests cover replacing, the backfill list and merging; memtools tests cover the reason requirement, the 400-word cap, handles removed, and reading by handle or name; router tests cover the curator prompt, the backfill parse and the `<people>` line; and live, after deploy the backfill writes profiles for people with 5+ facts, curator logs show profile rewrites with reasons (not every pass), and "what do you think of me?" makes the agent call `read_profile`.
- [ ] Fold facts into profiles (V3). Done when: store tests cover which facts fold, the threshold and retiring as history; `TestFoldPerson` covers batching, a failed batch, compaction and a rewrite that stays too long; and live, after the first fold the largest person keeps only kept-kind facts and a profile of at most 1024 words.

## Phase W: Own web tools and call size

**Goal:** web answers stay cheap and no model call passes `CONTEXT_TOKENS`.
**Exit:** a week of live use where web replies cost about as much as plain ones, and no `cost` line shows a prompt over `CONTEXT_TOKENS` for a single call.

- [ ] Own web tools (W1). Done when: tools tests cover search trimming, page offsets, bad URLs and daemon errors; the OpenRouter test shows no `openrouter:` server tools are sent; `WEBSEARCH_LIVE=http://127.0.0.1:3210 go test ./internal/tools -run Live` passes against the daemon; and live, after deploy `open-websearch.service` is running and "@<BOT_NAME> search the web: ..." makes the agent call `web_search`.
- [ ] One cap per call (W2). Done when: llm tests cover withholding results past the cap and `tool_choice` none, config tests cover the default and floor; and live, no single call over `CONTEXT_TOKENS` shows in a day of `cost` lines.
- [ ] Search instead of hedging (W3). Done when: the golden cases "searches the web for current figures instead of hedging" and "doesn't search the web for small talk" pass, and live, a question about current figures gets a sourced answer without being told to search.
- [ ] Dig, then answer from the results (W4). Done when: the golden case "answers a comparison from the page it read instead of saying it found nothing" passes, and live, a model-comparison question gets figures from the pages it read.
- [ ] Search chat claims, guard hedges (W5). Done when: `TestHedges` and `TestSearchNudge` pass, the golden case "searches before judging a claim instead of saying it hasn't checked" passes, and live, a day of `cost` lines shows web searches for factual claims and any "hedged without searching" retry is followed by a search.
- [ ] One dig retry after a thin search (W6). Done when: `TestRetryNudge` passes, the golden case "digs for local prices instead of saying it didn't find any" passes, and live, the log shows `tool web_search` lines on the Anthropic provider and a price question gets a figure.
- [ ] An estimate is an answer (W7). Done when: the golden cases "estimates a build when there are no official specs" and "converts dollar prices instead of withholding a rupiah total" pass, and live, an estimate request gets numbers instead of a refusal.
- [ ] Deep web search, switchable backend (W8). Done when: `TestDeepSearchBuiltin`, `TestDeepSearchFallbacks`, `TestClampRawTokens`, `TestResearcher` and `TestWebCommand` pass; and live, `!web` lists both backends, a search logs a `research digest` line under the raw budget, and `!web openrouter` logs `research search digest`.
- [ ] ~~Say "Searching..." during a deep search (W9).~~ Superseded by O13. Done when: live, a question that needs a search gets `Searching...` quoting it, then the answer quoting it too, and a chat question without a search gets no notice.

## Phase X: Rule adherence

**Goal:** replies follow the rules in long prompts: no leaked prompt, no stock fillers, banter played along with, chat-sized answers.
**Exit:** a week of live replies with no leak, no "Noted." opener, and short casual lines answered without bullets or sources.

- [x] Drop leaking replies; reply output cap (X1). Done when: `TestLeaks` and `TestMaxTokens` pass and main drops a leaking reply before tags and sending.
- [x] Filler openers fixed in code (X2). Done when: `TestPolish` and `TestOpeners` pass and the golden harness polishes replies like main.
- [x] Grouped rules with precedence (X3). Done when: the golden cases "plays along with a family legend instead of fact-checking it" and "answers a casual line in chat, not a report" pass, and the rest of the golden set fails no case the baseline didn't.
- [x] Reminder next to the request (X4). Done when: `TestPromptReminder` passes.
- [ ] Live check (X1-X4). Done when: the Phase X exit check passes.

## Phase Y: Reasoning command

**Goal:** an owner changes a provider's reasoning effort from chat.
**Exit:** live, `!reasoning high` changes the next reply's effort (the log line shows it); `!provider` to another provider and back keeps each one's own level; after a restart the level is still set, and a provider never set runs at `medium`.

- [x] `!reasoning` per provider, saved in SQLite, default `medium`, no `.env` keys (Y1). Done when: `TestReasoningCommand` (switches, restart, unknown stored level), `TestReasoningText`, `TestProvider`, `TestParseCommand` and `TestHelpText` pass.
- [ ] Live check (Y1). Done when: the Phase Y exit check passes.

## Phase Z: Context diet

**Goal:** the prompt carries the request, not the bot's own old reports, idle tools and silent members' states.
**Exit:** a week of live replies where owner DM prompts are well under the 38k-token first-round average before Z, with no golden case failing that passed before.

- [x] Drop the Google Workspace MCP server (I5 and I6, now removed from `DECISIONS.md`). Done when: the VPS `mcp.json` has no google server (backup kept) and the next startup logs 0 MCP tools.
- [x] Shorten the bot's own older lines; `chat_history` searches the window (Z1). Done when: `TestCompactOwn` and `TestOlderMessages` pass.
- [x] States only for active people (Z2). Done when: `TestActiveKeys` passes and main and the golden harness use `router.ActiveKeys`.
- [x] One place for each rule; reminder fixed (Z3). Done when: `go test ./...` passes and the golden set fails no case the baseline didn't.
- [x] Split `internal/router/router.go` into `router.go`, `system.go`, `prompt.go`, `parse.go` and `fit.go`, with no behaviour change. Done when: every original line is in the new files and `go test ./...` passes.
- [x] Settle the prompt's self-conflicts (Z4-Z11): scheduled-run instructions and tools in their own system prompt, figures, states vs transcript, health, todos vs facts, rules > persona > style, tier protection. Done when: `TestScheduledSystemPrompt` and `TestSystemPromptLevels` pass and the golden set fails no case.
- [ ] Live check (Z1-Z11). Done when: the Phase Z exit check passes.

## Phase R: Owner's agent

**Goal:** the owner gets a root-capable agent through the bot, as in tegoya, and nobody else does.
**Exit:** a week of live use on the VM where owner tasks finish with a status message whose last edit says how it ended, followed by the answer as a new message, and no non-owner request shows a `run_agent` call in the logs.

- [ ] Agent runner, owner-only tool, background answer, progress message, `!agent` (R1-R6, R8). Done when: `internal/agent` tests (result, flags, resume, stale session, errors, timeout, stop, queue, group-safe status) pass with `-race`; `TestOwnerToolsAgent`, `TestAgentTask`, `TestAgentToolBudget`, `TestOpenRouterUsage` and `TestAgentCommand` pass.
- [ ] The agent's customs folder (R9). Done when: `TestCustomsLoad` and `TestRunCustoms` pass, the contents are gitignored, and live, an `mds/` instruction changes the agent's next answer.
- [ ] Move to the VM (R7). Done when: the bot connects on the VM, the curator, web search and page reading work, the VPS copy is stopped and disabled, and an owner DM task ("uptime and free memory") answers, with its status message edited to "✅ Done …".
- [ ] Live check (R1, R8). Done when: the Phase R exit check passes.

## Phase O: v2, every reply is a Claude Code turn

- [x] Turn registry, control socket and `wagoya mcp` (O2). Done when: `TestTurnScoping`, `TestTurnExpiry` and `TestMCPServer` pass.
- [x] Model proxy (O3). Done when: `TestProxyForwards`, `TestProxyStream` and `TestProxyRefuses` pass.
- [x] The `claudecode` provider, roles and `send_image` (O1, O4-O8). Done when: `TestGuestTurn`, `TestOwnerTurn`, `TestReadOutbox` and `TestClaudeCodeProvider` pass.
- [ ] The guest sandbox on the VM (O5). Done when, as a guest: deleting `/etc/hosts` and reading wagoya's `.env` fail, a LAN scan is blocked, and a web question and a reminder work.
- [ ] Live on the VM (O1, O7, O8). Done when the owner's DM runs a command as root with a status message, a guest image request comes back as a photo, and the curator still saves facts.
- [ ] Cost check. Done when a day's average cost per reply on Claude Code turns is compared with v1's.
- [x] One reply path: Claude Code on OpenRouter only; `!provider`, `!reasoning` and the other providers removed (O10). Done when: `TestRequired` passes and all tests pass without the Anthropic SDK.
- [x] Files up to 128 KB for turns (O11). Done when: `TestCleanFileName`, `TestDocuments`, `TestAttachFile` and `TestLastFile` pass.
- [x] Turn limits per role, one failure message, no search notice (O13). Done when: `TestMaxTurns` and `TestTurnFailure` pass.
- [x] `!stop` and `!abort` (O14). Done when: `TestStopTurns` and `TestStopCommand` pass.
- [x] Tag v2.0.0 (O9).

## Phase AA: Scheduled agent tasks

**Goal:** the owner's agent does a task every day at a set time without being asked.
**Exit:** a week in which a daily task runs once each day and its answer reaches the owner's DM.

- [x] Daily tasks from `customs/schedule.json` (AA1). Done when: `TestLoadSchedule`, `TestSchedAction` and `TestRunAgentSchedule` pass.
- [ ] Live check (AA1). Done when: the Phase AA exit check passes.

## Phase AB: Persona, honestly

**Goal:** the owner can read the live persona, and the bot never claims a persona change it didn't make.
**Exit:** `!persona` in the owner's DM returns the stored text byte for byte, and a week with no reply claiming a persona edit the stored persona doesn't have.

- [x] `!persona` (AB1). Done when: `TestPersonaText` and `TestParseCommand` pass, `!help` lists it, and it refuses in a group.
- [x] Persona read, write and delete rule (AB2). Done when: `TestPersonaRule` passes and `go test ./...` passes.
- [ ] Live check (AB1, AB2). Done when: the Phase AB exit check passes.

## Phase AC: Facts that stay true

**Goal:** the facts table holds only facts that are true, with repeats rewritten into one, and no history of rows a rewrite absorbed.
**Exit:** after a pass, a person's facts hold no pair that says the same thing, every fact a rewrite absorbed is gone from the table, and `data/backup/` has the copy taken before it.

- [x] `!compact` and `wagoya compact`, the fact compaction pass (AC1). Done when: `TestCompactFacts`, `TestCompactFactsIgnoresOtherPeople`, `TestCompactFactsIntoExistingText`, `TestPeopleWithFacts`, `TestBackup`, `TestParseFactCompact`, `TestParseFactCompactRejects`, `TestCompactFactsPass`, `TestCompactFactsNothingToDo` and `TestCompactBatches` pass, `!help` lists it, and it refuses in a group.
- [ ] Live check (AC1). Done when: a pass on the live database reports its rewrites and deletions, the report names the copy, and `search_facts` still finds what people asked about.

## Phase AD: Facts worth keeping

**Goal:** the knowledge base holds what is worth knowing about a person and nothing about the assistant's configuration, a pass reads counts rather than every fact, and a fold leaves no rows behind.
**Exit:** a week with no persona, command or wagoya fact saved; a curator pass whose prompt carries no fact text; and after a fold, the profile holds what its facts said and those rows are gone from the table.

- [x] One worth-it test (AD1). Done when: `TestCuratorWorthItTest` passes and both curator prompts and `save_fact` state it.
- [x] Curator sees counts (AD2). Done when: `TestCuratorPromptAndParse` and `TestProfilePromptAndParse` pass with counts, and `go test ./...` passes.
- [x] Folded facts deleted (AD3). Done when: `TestFoldFacts` and `TestFoldPerson` pass with rows deleted, and a fold takes a database copy first.
- [ ] Live check (AD1-AD3). Done when: a curator pass on the live database saves nothing about the assistant, and a fold logs its copy.

## Phase AE: Worth keeping, tightened

**Goal:** the same worth-it test refuses noise of every kind, not only configuration, and a fold runs every 30 foldable facts.
**Exit:** both curator prompts and `save_fact` state the generic test, and a 30th foldable fact triggers a fold.

- [x] One refusal for any noise (AE1). Done when: `TestCuratorWorthItTest` passes on both curator prompts and `save_fact` states the same test.
- [x] Fold every 30 facts (AE2). Done when: `TestFoldThreshold` passes and `go test ./...` passes.

## Cycle: feature and maintenance

**Feature turn**
1. Add the idea as a Question row in `DECISIONS.md`. Triage it to TBD, Inspect or Decided.
2. When its rows are Decided, add tasks here under a new lettered phase, in the usual task format.
3. Build, verify, and tick each task only when its check passes.

**Maintenance turn** (monthly)
- [ ] whatsmeow and SDK upgraded; whatsmeow tracks WhatsApp protocol changes, so stale versions break (A2). Done when: `go get -u go.mau.fi/whatsmeow anthropic-sdk-go` + `go mod tidy`, `go test ./...` passes, redeploy, and the live DM check works.
- [ ] Bugs and incidents triaged (all). Done when: each has a task or a Decided won't-fix.
- [ ] Docs match reality (all). Done when: no Decided row contradicts the code or `ARCHITECTURE.md`.
- [ ] Stale rows closed or reopened (all). Done when: no TBD or Inspect row is older than one cycle.
