# Penne

A review-first IDE for the age of coding agents.

Penne is built for the way code gets written now: agents draft, people steer,
review, and merge. It puts understanding changes at the centre, with
syntax-aware diffs, a three-way merge resolver, and a clear view of every
agent session (what it is working on, whether it is still working, and what
needs your attention). It is also a capable editor: LSP-powered navigation,
completion, and diagnostics, with calm, readable defaults.

Penne is agent-neutral and local-first: bring the CLI agents and models you
already use. Penne is a native macOS app first. Because it is built on
[Flatte](https://github.com/lunguini/flatte), the same app also runs in a
terminal (including over SSH), and later in the browser.

> **Status:** early development. Expect rough edges.

## Requirements

- **macOS** for the window (the terminal UI, `penne -tui`, runs on macOS and
  Linux).
- **Go** to build it (Homebrew installs it for the build).
- **[zmx](https://github.com/neurosnap/zmx)**: each terminal runs as a zmx
  session, so its shell outlasts Penne, comes back on relaunch, and any other
  terminal can attach to it (`zmx ls`, then `zmx attach <name>`). Homebrew
  installs it with Penne. Without it Penne runs plain shells, which end when
  it quits; turn it off in Settings ▸ Terminal ▸ Keep shells running with zmx.
- **git** for the review, diff and branch features.
- **[Claude Code](https://claude.com/claude-code)**, **[Codex](https://github.com/openai/codex)**
  or **[Gemini CLI](https://github.com/google-gemini/gemini-cli)** (optional)
  for the agent sessions pane: Agents ▸ Connect adds Penne's hook to the
  agent's settings once you confirm. Codex runs a new hook only after you
  trust it in its `/hooks` view.

## Install

While the repository is private, it is its own Homebrew tap. Homebrew builds
Penne from source, so you need git access to this repository:

```bash
brew tap lunguini/penne https://github.com/lunguini/penne
brew trust --formula lunguini/penne/penne
brew install penne
```

Then open a project from the terminal:

```bash
penne ~/Projects/my-project   # or just penne, in the project
penne -tui                    # in the terminal instead of a window
```

The folder you launch in is the file tree. Penne reopens your editor tabs,
unsaved edits and added projects wherever you start it; terminals belong to
the folder they were opened in.

Update, try the latest `main`, or remove it:

```bash
brew update && brew upgrade penne
brew uninstall penne && brew install --HEAD penne
brew uninstall penne && brew untap lunguini/penne
```

To build without Homebrew: `go run ./cmd/penne .` in a clone, with zmx
installed (`brew install neurosnap/tap/zmx`) for lasting terminals.

## Release

Push a tag. The release workflow tests it, creates the GitHub release and
updates the formula:

```bash
git tag v0.1.0 && git push origin v0.1.0
```

## License

MIT — see [LICENSE](LICENSE).
