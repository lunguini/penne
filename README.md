<p align="center"><img src="assets/logo.svg" alt="Penne" width="128" height="128"></p>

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
- **macOS 12** or later, on Apple silicon or Intel.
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

Install Penne.app with Homebrew, which also adds the `penne` command and
zmx. Both taps are third-party, so Homebrew loads their cask and formula
only once you trust them:

```bash
brew tap lunguini/tap && brew tap neurosnap/tap
brew trust --cask lunguini/tap/penne
brew trust --formula neurosnap/tap/zmx
brew install --cask lunguini/tap/penne
```

**Can't copy apps to /Applications** (a managed Mac, no admin rights)?
Either install the app in your own Applications folder:

```bash
brew install --cask --appdir=~/Applications lunguini/tap/penne
```

or install `penne-cli`, which keeps Penne.app inside Homebrew's folder and
adds the `penne` command, so nothing is copied to an Applications folder:

```bash
brew tap lunguini/tap && brew tap neurosnap/tap
brew trust --formula lunguini/tap/penne-cli neurosnap/tap/zmx
brew install lunguini/tap/penne-cli
```

Install one or the other: both provide `penne`.

Open Penne from Applications (it reopens the last project), or a project
or file from the terminal:

```bash
penne ~/Projects/my-project   # or just penne, in the project
penne README.md               # a file opens in its repository
penne -tui                    # in the terminal instead of a window
```

The folder you launch in is the file tree. Penne reopens your editor tabs,
unsaved edits and added projects wherever you start it; terminals belong to
the folder they were opened in.

With Files focused, type a name to jump to a visible entry. Press `/` to
filter the tree by file name, including files inside collapsed folders. In
a very large project, folders Penne has not read yet are left out until you
open them; Go to File (`⌘P`) finds their files too. Press `Esc` to return to
the original tree. In Settings, use `Tab` and `Shift-Tab`
to move between controls.

Update or remove it:

```bash
brew upgrade --cask penne              # penne-cli: brew upgrade penne-cli
brew uninstall --cask penne            # --zap also removes settings and state
```

Penne.app is signed ad hoc, not notarized: the cask clears the quarantine
flag so it opens without a Gatekeeper prompt. A copy downloaded from the
[releases](https://github.com/lunguini/penne/releases) needs
`xattr -dr com.apple.quarantine Penne.app` (or right-click ▸ Open) the
first time.

Moving from the old formula (`lunguini/penne` tap):

```bash
brew uninstall penne && brew untap lunguini/penne
```

then install as above.

To build from source: `go run ./cmd/penne .` in a clone (Go 1.26), with
zmx installed for lasting terminals (`brew tap neurosnap/tap`, `brew trust
--formula neurosnap/tap/zmx`, then `brew install neurosnap/tap/zmx`).
`scripts/app.sh v0.0.0 dist` builds Penne.app (needs `brew install librsvg`
for the icon).

### Latest work in progress

To try what's on `main` before it's released, build the `penne` command
with Go 1.26 or newer:

```bash
GOPROXY=direct go install github.com/lunguini/penne/cmd/penne@main
```

`GOPROXY=direct` fetches straight from GitHub, so you get the newest commit
rather than a copy the Go module proxy cached earlier. Run the same command
again to update. This installs only the `penne` command (in `$(go env
GOPATH)/bin`, which needs to be on your `PATH`), not Penne.app or zmx.
For terminals that outlive Penne, add zmx:

```bash
brew tap neurosnap/tap && brew trust --formula neurosnap/tap/zmx
brew install neurosnap/tap/zmx
```

Builds from `main` aren't tested as a release is, so expect rough edges.

## Release

Push a tag. The release workflow tests it, builds Penne.app (universal,
icon from `assets/logo.svg`), attaches it to the release, and updates the
`penne` cask and `penne-cli` formula in lunguini/homebrew-tap. A
tag with a `-` (`v0.2.0-rc.1`) is a pre-release and leaves the cask alone.

```bash
git tag v0.1.0 && git push origin v0.1.0
```

The workflow needs the `HOMEBREW_TAP_TOKEN` organization secret: a token
that can write contents to lunguini/homebrew-tap.

## Security

Dependabot alerts and security updates, CodeQL code scanning and secret
scanning (with push protection) are on for this repository, and
`.github/dependabot.yml` proposes weekly dependency updates (Flatte stays
pinned by hand). The `security` workflow runs govulncheck on every push and
weekly, and fails when Penne's code reaches a known vulnerability.

## License

MIT — see [LICENSE](LICENSE).
