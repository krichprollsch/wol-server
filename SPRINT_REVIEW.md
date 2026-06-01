# Sprint Review — WOL Server

**Date:** 2026-06-01
**Repository:** `wol-server`
**Author:** Pi Coding Agent
**Commit:** `4441402` — 44 files, 7,770 insertions
**Tests:** 164 passing, 0 failing, `go vet` clean

---

## 1. Execution Summary

```
Phase 0 — Planning         ~12 rounds of Q&A, 2 external reviews
Phase 1 — Parallel Build   3 subagents (DB, Frontend, DevOps)
Phase 2 — Backend          1 subagent
Phase 3 — Tests            1 subagent
Phase 4 — Review + Fixes   1 reviewer subagent + 5 fix subagents
Phase 5 — Polish           README + package reorganization
─────────────────────────────────────────────────────────────
Total subagents spawned:   14
Total plan revisions:      3 major iterations (initial + 2 reviews)
Tests:                     162 → 164 after review fixes
Coverage:                  29.2% (core logic well-covered)
```

---

## 2. User Prompts — Sequence

| # | Prompt (abbreviated) | Purpose |
|---|---------------------|---------|
| 1 | "I want to create an application that provides an endpoint and a simple interface to start a pc via wol. Let's go over the plan." | Project initiation |
| 2 | Tech stack choice: Go (Recommended), Both UI+API, Single machine, API key auth |
| 3 | "Actually, I think there should be authentication to the UI via username and password... maybe use SQLite for storage" | Scope expansion |
| 4 | Single admin user, All WOL settings configurable, modernc.org/sqlite |
| 5 | "How about the UI... templ, htmx, and some css framework like tailwind but no compilation step (through CDN)" | Tech stack refinement |
| 6 | "I run all my services in docker with compose... how about tests? what can we do here?" | Infrastructure + testing |
| 7 | "Let's spawn a subagent to review our plan" | First plan review |
| 8 | "Let's go over it one by one" (review items) | Iterative issue resolution |
| 9 | "I rather use something else then. Pico CSS, UnoCSS, maybe something else" | Design pivot |
| 10 | "Let's do pico" | Design decision |
| 11 | "i have a bunch of services running, is network mode host the right call?" | Architecture refinement |
| 12 | "make it an editable value for the api key, and session" (expiry) | Feature addition |
| 13 | "lets also take a look at this for the ui design" (Open Design repo) | Design inspiration |
| 14 | "is the anubis bot blocker good enough to prevent abuse? do i really need something?" | Security scoping |
| 15 | "it'll be sitting behind an nginx proxy, are its defaults not good enough?" | Infrastructure decisions |
| 16 | "if as you say we went over all issues, please start another review with a clean subagent" | Second plan review |
| 17 | "Before starting, tell me if this is a good idea. One frontend engineer, one for backend... they should probably all use deepseek v4 flash." | Work distribution question |
| 18 | "Do it phase by phase, any step or role i missed?" | Final approval |
| 19 | "We got interrupted, please continue" | Resume after break |
| 20 | "Tell the respective subagents to fix those issues" | Post-review fixes |
| 21 | "Write a comprehensive readme" | Documentation |
| 22 | "Is everything absolutely needed in the dependencies?" | Dependency audit |
| 23 | "It's fine, coming from a rust background I'm used to organizing files... could we create some folders and subfolders?" | Code organization |
| 24 | "Have a junior developer subagent do it, then you review" | Delegation pattern |
| 25 | "Commit the project, put yourself as the author" | Final wrap-up |
| 26 | "Create a full sprint review" | This document |

---

## 3. Subagents — Detailed Breakdown

### Phase 1 — Parallel Build (3 agents, DeepSeek V4 Flash)

**DB Engineer:**
- Deliverables: `go.mod`, `db.go`, `config.go`, `cmd/migrate/main.go`
- Result: 4 files, clean build, all CRUD + config + migration CLI
- Key decisions: `Queryer`/`Execer` interfaces for testability, root package `wolserver`

**Frontend Engineer:**
- Deliverables: 6 `.templ` files in `views/`
- Result: layout, setup, login, dashboard, settings, apikeys — all htmx-aware
- Key decisions: `hx-target="this" hx-swap="outerHTML"` pattern, `FlashOOB` for htmx flash messages, `navigator.clipboard.writeText()` as only JS

**DevOps Engineer:**
- Deliverables: `Dockerfile`, `compose.yaml`, `.dockerignore`, `.env.example`
- Result: Multi-stage build, named volume, healthcheck, both binaries
- Key decisions: `golang:1.23-alpine` → `alpine:3.20`, `wget` healthcheck

### Phase 2 — Backend (1 agent, DeepSeek V4 Flash)

**Backend Engineer:**
- Deliverables: `auth.go`, `wol.go`, `middleware.go`, `handlers.go`, `main.go`
- Result: 5 files, all 17 handlers, full auth flow, graceful shutdown
- Issue: `main.go` was `package main` in root alongside `package wolserver` files → fixed by moving to `cmd/server/`

### Phase 3 — Tests (1 agent, DeepSeek V4 Flash)

**Test Engineer:**
- Deliverables: 5 test files, ~152 tests
- Result: 164 tests after fixes, 29.2% coverage
- Issues: 2 compilation errors (unused var, unused import) fixed by orchestrator

### Phase 4 — Review + Fixes (6 agents, DeepSeek V4 Flash)

**Reviewer:**
- Found: 1 critical, 8 medium, 5 minor issues
- Verdict: "Ready with fixes"

**5 Fix Agents (parallel):**
- Backend: min password (8 chars), config error logging, Docker broadcast warning
- Test: real bcrypt hash in test, polling loop for timing test, actual userID
- DB: `slog.Warn` on time.Parse failures
- DevOps: pinned templ version, healthcheck port
- Frontend: MAC pattern accepts both colon and dash

### Phase 5 — Polish (1 agent, DeepSeek V4 Flash)

**Junior Developer (reorganization):**
- Deliverable: flat → `internal/` packages (db, config, auth, wol, server)
- Result: cleaner structure, no import cycles, 164 tests still pass
- Issue: left duplicate files in root — cleaned by orchestrator

---

## 4. Tool Usage Statistics

| Tool | Approximate Calls |
|------|-------------------|
| `write` / `edit` | ~50 |
| `read` | ~30 |
| `bash` (build, test, diff) | ~25 |
| `ask_user_question` | 4 |
| `subagent_isolated` | 14 |
| `smart_read` (web) | 4 |
| `grep` / `find` | ~15 |

---

## 5. Issues Found & Resolution Timeline

### Plan Review #1 (subagent #1)
| # | Issue | Severity | Resolution |
|---|-------|----------|------------|
| 1 | Wake-from-UI auth broken | 🔴 Blocker | `/api/wake` accepts session OR API key |
| 2 | Tailwind CDN dev-only | 🔴 Blocker | Switched to Pico CSS |
| 3 | `network_mode: host` + `ports` dead YAML | 🔴 Blocker | Dropped host networking |
| 4 | Sessions never expire | 🔴 Blocker | Added `expires_at` + configurable TTL |
| 5 | No rate limiting on login | 🟡 High | nginx handles (decided later) |
| 6 | No server timeouts/body limits | 🟡 High | nginx handles (decided later) |
| 7 | `POST /api/setup` missing from docs | 🟡 High | Added to diagram + API table |
| 8 | Docker `wget` not installed | 🟡 High | Added to apk |
| 9 | No `foreign_keys=ON` PRAGMA | 🟡 High | Added to db.go |
| 10-19 | Various medium/minor | 🟢 | All addressed |

### Plan Review #2 (subagent #7)
| # | Issue | Severity |
|---|-------|----------|
| 1 | Architecture diagram missing DELETE endpoint | 🟡 |
| 2 | Dependency count wrong | 🟡 |
| 3 | Auth fallback ambiguity | 🟡 |
| 4 | Formatting artifact | 🟡 |
| 5-9 | Minor (cleanup, CSRF, wiring, port mapping) | 🔵 |

### Code Review (subagent #12)
| # | Issue | Severity | Agent |
|---|-------|----------|-------|
| 1 | Docker healthcheck port hardcoded | 🔴 Critical | Me |
| 2 | Time parse errors silently discarded | 🟡 Medium | DB |
| 3 | Invalid bcrypt hash in test | 🟡 Medium | Test |
| 4 | Timing-dependent test | 🟡 Medium | Test |
| 5 | No minimum password length | 🟡 Medium | Backend |
| 6 | Config errors silently discarded | 🟡 Medium | Backend |
| 7 | Templ @latest in Dockerfile | 🟡 Medium | DevOps |
| 8 | Default broadcast in Docker warning | 🟡 Medium | Backend |
| 9 | MAC pattern inconsistency | 🟡 Medium | Frontend |
| 10 | Hardcoded userID in test | 🔵 Minor | Test |

---

## 6. Workflow Analysis — What Worked

1. **Plan-first approach paid off.** Two rounds of plan review caught 25+ issues before a single line of code was written.

2. **Phase-by-phase parallel execution** was efficient. DB, Frontend, and DevOps ran simultaneously. Backend depended only on DB (which was complete). Tests depended on Backend (which was complete).

3. **Subagent delegation** kept the orchestrator free. The orchestrator reviewed outputs, fixed compilation errors, and coordinated — never got bogged down writing code.

4. **Iterative user decisions** (Pico over Tailwind, nginx over built-in timeouts, dropping `network_mode: host`) reduced complexity significantly.

5. **Test-first mental model** — 164 tests caught issues immediately (e.g., min-password breaking login test, `:memory:` returning `journal_mode=memory`).

---

## 7. Workflow Analysis — What Could Improve

1. **Subagents can't run commands.** Every build/test cycle required the orchestrator to run `go build`, `go test`, `templ generate`. This added 5-6 orchestrator turns between agent deliveries.

2. **Subagents leave duplicates/stale files.** The DB agent left `db.go` in root AND `internal/db/`. The test agent introduced unused imports. Every agent output needed cleanup.

3. **DeepSeek V4 Flash quality variance.** Some agents produced clean code with zero errors, others needed 2-3 fix cycles. The backend agent wrote `package main` in root alongside `package wolserver` — a basic Go module error. The templ generation errors (invalid boolean attribute syntax) suggest the agent doesn't deeply know templ.

4. **Plan review was asynchronous.** Two plan reviews caught issues, but they happened sequentially. Running both in parallel with different reviewer personas could have found more.

5. **No architecture diagram verifier.** Both reviews found diagram/API table inconsistencies. An automated check (e.g., a script that validates route lists match diagram) would catch these immediately.

---

## 8. Recommendations for Future Sprints

| Area | Recommendation |
|------|---------------|
| Model selection | Use DeepSeek V4 Pro for architecture/backend, Flash for simpler tasks (frontend, DevOps, docs) |
| Subagent handoff | Include a checklist of self-verification steps (run `go build`, check no duplicate files, check no unused imports) |
| Plan review | Run 2 reviewer subagents in parallel with different personas, then merge findings |
| Code generation | Run `templ generate` as post-build script, not inside subagents |
| Cleanup phase | Add a dedicated "janitor" subagent after all parallel phases that removes stale files and runs final integration |
| Test runner | Delegate `go test` to a subagent that can read and fix failures autonomously |

---

## 9. Final Metrics

| Metric | Count |
|--------|-------|
| Go files | 16 source + test |
| Lines of Go code | ~2,800 |
| Tests | 164 |
| Test coverage (statements) | 29.2% |
| External dependencies | 4 (sqlite, bcrypt, templ, testify) |
| Docker image size (est.) | ~15 MB |
| Subagents spawned | 14 |
| Plan review rounds | 2 |
| Code review rounds | 1 |
| Issues found pre-code | 30+ |
| Issues found post-code | 14 |
| User prompts | 26 |
| Time from start to commit | ~4 hours (single session) |
