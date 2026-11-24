# Penne Development Guide

Penne (module `github.com/lunguini/penne`) is a review-first IDE built on
[Flatte](https://github.com/lunguini/flatte): supervise coding agents,
understand and merge what changed, and edit code in a calm, readable
environment. One codebase runs as a TUI (including over SSH), a native GUI,
and in the browser.

## Quality bar

Penne is production software, not a spike. The phased roadmap is about
engineering rigor, not hedging.

- Correctness first: TDD (red→green), unit tests for logic, golden snapshots
  for views, `-race` on touched packages, `go vet` on darwin and
  `GOOS=windows`, `gofmt` clean, and a real-terminal pass wherever behaviour
  depends on the terminal.
- Typing latency is a gate: keystroke→frame p99 < 16 ms on a 10k-line file.
- Keep momentum: drive each scoped unit to done; stop only when blocked, when
  a decision belongs to the user, or at a TTY/GUI verification gate.

## Internal docs (`.docs/`, git-crypt)

All internal documents (design, status tracker, evaluation log, plans,
research) live in `.docs/` with opaque names (`dNN.md`); `.docs/index.md`
maps them. Read the index first.

- **Rely on it**: the status tracker is the answer to "what's done and what's
  left". Verify against code when in doubt.
- **Update it** in the same commit as any change it describes. New doc → next
  free `dNN.md` + a row in the index; never put the topic in the filename.
- Never copy `.docs` content into public files, code comments, or commit
  messages.
- If `.docs/` files look like binary garbage the repo is locked: stop and ask
  for `git-crypt unlock`. Never overwrite an encrypted blob with plaintext.

## Commands

```bash
go test ./...
go vet ./... && GOOS=windows go vet ./...
go run ./cmd/penne [path]          # native macOS window (primary surface)
go run ./cmd/penne -tui [path]     # terminal (secondary; needs a real TTY)
go run ./cmd/penne -snapshot out.png [-open file] [-dark=false] [path]
```

The native macOS window is the primary surface. The terminal is secondary
and is also where golden snapshots run. Verify GUI changes visually with
`-snapshot` (offscreen, no display needed), in both themes.

### Flatte dependency

`go.mod` pins commits of Flatte's pushed `penne` branch, so a clone of this
repo builds by itself. Local work may use a gitignored `go.work` pointing at
a Flatte checkout (`use . ../flat/<checkout> ../flat/<checkout>/window`).

When Penne starts using a Flatte change, push it to `penne` first, then pin it
in the same Penne commit:

```bash
export GOWORK=off
GOPROXY=direct go get github.com/lunguini/flatte@penne github.com/lunguini/flatte/window@penne
go mod tidy && go vet ./... && go test ./...
```

`GOWORK=off` must pass before every push. Never force-push Flatte's `penne`:
the pins name its commits. Return to releases once Flatte has one with these
changes.

Golden snapshots have no auto-update flag: edit the golden under `testdata/`
by hand when a view change is intentional. Goldens are ANSI-stripped and
pinned to a fixed width — no wall clock or randomness in `View`.

## Architecture

- `cmd/penne` — entry point.
- `internal/app` — the single Flatte `App`: one `State`, `Handle`, pure `View`.
- `internal/*` — buffer, syntax, lsp, diff, merge, agent, term, workspace,
  config. Services (LSP servers, agents, PTYs, git, watchers) run as
  goroutines/processes and report back through named `StateUpdate`s.
- Everything starts `internal/`. A package becomes public, or moves upstream
  into Flatte, only after the pattern repeats; record the evidence in the
  evaluation log.
- Frame composition uses `flatui/layout` node trees, as in Flatte samples.

## Principles

Flatte's principles apply unchanged (single source of truth, pure view, no
messages, no policy in core, all mutation on the loop goroutine, abstraction
is found not designed, agent-tractable edits, push back when there is a better
way). Penne adds:

- **Reading beats writing** — optimise every surface for comprehension.
- **Agent-neutral, local-first** — no vendor or account in core.
- **Exact state over guessing** — protocol/hook signals first; heuristics are
  labelled fallbacks.
- **Calm defaults** — colour carries meaning; the baseline must look good
  without configuration.

## Working conventions

- Conventional Commits (`type(scope): subject`), release-driving types.
- No `Co-Authored-By` or "generated with" trailers.
- Update the status tracker in the same commit as the change; append findings
  (including what got worse, and Flatte friction) to the evaluation log.
