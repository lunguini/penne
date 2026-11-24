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

## Install

While the repository is private, it is its own Homebrew tap. Homebrew builds
Penne from source with your GitHub git login:

```bash
brew tap lunguini/penne https://github.com/lunguini/penne
brew trust --formula lunguini/penne/penne
brew install penne
```

`brew upgrade penne` takes the next release. To release, push a tag:
`git tag v0.1.0 && git push origin v0.1.0`; the release workflow tests it and
updates the formula.

## License

MIT — see [LICENSE](LICENSE).
