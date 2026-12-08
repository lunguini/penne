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
  into Flatte, only after the pattern repeats (design-system components are
  the exception: see Building blocks); record the evidence in the
  evaluation log.
- Frame composition uses `flatui/layout` node trees, as in Flatte samples.

## Building blocks (search before you add)

Before adding a type, helper or pattern, look here and grep for one that does
the job. When something close exists, extend it instead of writing a sibling;
when nothing fits, say why in your report. Flatte's own building blocks are
in its `quick-reference.md` (layout nodes, `kit` widgets, effects): use those
before writing a Penne one.

**General UI components go into Flatte first.** When Penne needs a component
Flatte has no equivalent for (a list popup, a row with an aligned detail
column, a footer section, a selection style), build it in Flatte's `kit` or
`layout` with the design system in place, push it to Flatte's `penne`
branch, pin it, then use it from Penne. Only something particular to Penne
(tied to its domain, of no use to another app) stays in Penne. Flatte's
components must look finished with no options set: Penne passes content and
state, not padding, colors or font families. Penne code that sets those by
hand to make a Flatte piece look right is a gap in Flatte: fix it there. The
"only after the pattern repeats" rule in Architecture is for Go packages and helpers,
not for design-system components.

| Need | Use |
|---|---|
| A press that may become a drag (tabs, splitters, rail buttons) | `pointerHold` (`internal/app/hold.go`) and its two-cell threshold; keep only the payload in your feature |
| Something drawn at a point or over part of a pane (a drag image, a drop preview) | a Flatte `Overlay` placed with `NodeBase.At` (from the frame, or from its `Anchor`'s top-left; on an anchor, `Grow(1)` covers it in this frame); `Box{Background: color.Transparent}` on its root makes the layer see-through. A dropped tab's line is the strip's own: `kit.Tabs.InsertAt`. See `dragGhost`, `dropPaneHighlight` (`dropview.go`); never spacer rows, alpha-0 colors or last frame's rects in View (ast-grep `no-last-frame-view`). Pointer shapes while dragging: `Frame.Pointer` (`PointerShapeGrabbing`) |
| Mouse routing | `(*State).mouse` in `mouse.go` routes by active hold, overlay, then area; add a handler in your feature's file and one call there. Transient popovers at the caret (completion, quick fixes) go first: a press on their rows is theirs, the wheel over them scrolls their rows (`listScroll.wheel`; a wheel event is a press, so test it before choosing a row), any other press closes them and goes on. The diagnostic hover takes the wheel over itself the same way; elsewhere a wheel or press closes it |
| Something that fits or falls back by width | `layout.Fit` (with `MinWidth`); tab strips: `kit.Tabs.AutoFill` chooses from current host metrics and reports the filled branch at `Tabs.ID + ".fill"` (read it from layout events only for event policy, such as a close hold keeping the strip under the pointer); the room a strip leaves: `kit.Tabs.Rest`. Never size or render from prior-frame rects (`s.rects`, `s.pointRects`) or substitute magic overheads |
| Pane borders | `vsplit`, `hsplit`, `settingsSplit` (`splitters.go`), sizes in `paneSizes` (kept by `restore`) |
| Workspace panes and tabs | `State.panes` is the one pane list; `splitBox.Pane` indexes it. `paneState` owns mixed `paneTab`s, the shown index, editor view state and shared tab scroll; `paneView.node` chooses the shown tab's body. `paneTab.terminal` refers to a terminal in exactly one pane. The code view's position (`viewPos`) belongs to the shown file tab, with its scroll kept on `paneTab.pos` while another tab shows (`placeShown`, run by `setCurrentFile` and `loadPanes`); a background tab's scroll is saved in `restore.Tab.View`, and a path change must remap `posOf`. |
| Filtering the Files tree | `treeSource` is the canonical unexpanded tree, with Files Hide already applied. `treeFind` uses the shared `nameMatcher` for case-insensitive substrings and snapshots `treeSource`, directories, ignored entries and agent scope once in `rebuildTree`; refreshes read that immutable `treeFindSnapshot`. Agent scope uses `narrowNodes`' shared `pruneTreeNodes`. Search counts use `pluralWord` for match/matches; the temporary paged `Tree` preserves the base tree's selection, expansion and scroll. |
| Side panes, rail buttons | `tools` and `sideColumn` (`tools.go`, `sides.go`); `railButton` |
| A file's icon (tree, tabs, launcher) | `fileIcon(path)` (`internal/app/fileicon.go`): well-known names, then name beginnings, then the extension, else `layout.IconFile`; add a file kind there, never a per-site switch. Which files are Markdown is `markdownExts` (`markdown.go`), read by both `fileIcon` and `isMarkdown` (ast-grep `one-markdown-rule`) |
| Pane header, empty state, list rows, settings rows, segmented choices | `sectionTitle`, `emptyState`; `kit.ListRow`, `kit.Setting`, `kit.Section`, `kit.Segmented` |
| Plural words and suffixes | Use `pluralWord(n, one, many)` (`view.go`); `plural(n)` delegates with `""` and `"s"` for suffix-format call sites (ast-grep `one-plural-branch`) |
| A setting | a `settingDef` (`settings.go`): saved, searchable and resettable for free. `loadSettings` resolves `settings.path` once for startup; saves and `files.check` reuse it. Saving (`saveSettings`, `settingsfile.go`) rewrites only the changed keys in place (`config.Edit` on `tailscale/hujson`: comments, order and unknown keys stay) and never writes a file that does not parse (`config.Parse` reads JSONC); edits apply live, merged with unsaved page changes by `config.Merge`. |
| A command ID, label, default chord, preset override, or Shortcuts projection | `commands` and `presets` (`commands.go`) are the registry; `shortcutSettings` and `shortcutTreeNodes` (`keymap.go`) project it. A binding is a chord or two (`keyBinding`, `"cmd+k m"`; `keychords.go`): read it with `s.bindings(id)` (`s.keys(id)` has the one-stroke chords, for `s.is`), never a hard-coded `k.Mod`/`k.Rune` check for a command. Every binding needs a form a terminal can send (`keyBinding.sendable`, from `terminalStrokeRules`: no ⌘, Ctrl+Shift+char, Ctrl+backtick, or Ctrl+Tab; the same table drives `termLabel`; `TestEveryBindingHasATerminalFallback`), and presets may not clash (`TestPresetsHaveNoClashes`). |
| A control's tooltip that names its command's chord | `s.tip(label, id)` (`commands.go`); split buttons `s.splitTip()` (ast-grep `tip-from-keymap`) |
| An agent state's dot color and legend label | `stateLegend` (`agentlist.go`) is the state-group table; `stateColor` and `legend` both read it |
| Columns, tabs, wrapping in text | the document's `editor.Tabs` (`DisplayCol`, `ColAt`, `Advance`, `Wrap`); `s.tabStops()` where no document is at hand. No package-level state |
| A pane's carets and edits | its file tab's `editor.View` (`s.currentFile().doc`, `s.paneFileAt(i).doc`, `s.viewForFile(f)`); `openFile.doc` is the shared `editor.Doc` (text, history, save state) and has no carets. A file shown in no pane uses `editor.UnshownView`. `currentFile()` uses the active file tab or the most recently active editor pane when a terminal is shown. |
| Terminal process and screen | `terminal` and `terminals.list` (`terminal.go`); a terminal has no pane index. `terminalPane(tm)` finds its pane tab; a terminal with no tab is hidden, its shell running (`termhide.go`: `terminalHidden`, `hideTab`, `placeTerminal`; removing a tab: `untab`), and `terms.current()` is the most recently shown terminal. Resolve its shell's cwd with `tm.restoreDir()` (process cwd, then OSC 7, then start directory) for split starts, copied folder paths and link lookup; `tm.place()` is only the terminal's reported OSC 7 location. |
| Line-oriented edits | `multilineSelection`, `selectedLines` and `indentLines` (`lineediting.go`) select each affected line once; use `replaceLineRanges` to adapt edits to `editor.View.ReplaceRanges(matches, texts, keepSelections)`, which applies one undo step and preserves selection endpoints. `ReplaceEach` collapses selections, so it does not fit block indent or comment toggles. Comment syntax comes from `syntax.LineComment(language)`; unsupported syntaxes disable the menu item and show a notice when invoked by shortcut. Line-end deletion is `editor.View.DeleteToLineEnd`, symmetric with `DeleteToLineStart`. |
| Highlighting rules for a language | `internal/syntax/queries/<lang>.scm` replaces the grammar's query, or with a first line `; extends` appends to it (later patterns win in gotreesitter). Languages that share rules share a base: `; extends <base>` puts `<base>.scm`'s own lines first (`tsx` extends `typescript`, which with `javascript` extends `_ecma`; `cpp` extends `c`); never copy patterns between files. A name where it is declared is `@function` (`KindFunction`, methods too) and any call is `@function.call` or `@function.method.call` (`KindMethod`), in every language, as IntelliJ colours them (`TestDeclarationAndCallKinds`). Pin a change with `testdata/captures/*.golden` (`TestQueryCaptureGoldens`). Token fixes the query cannot make go in a post-pass beside `goPass` / `todoPass`; new kinds get a colour in `codePaletteOf` |
| Drawing code | `renderLine` / `renderRange` with a `codeStyle`; diff rows: `diffRows` |
| A diff tab's sides | `diffView` (`diffview.go`): the base from `vcs.Show` (also a file whose folder is gone), the disk side by `readDiffDisk`, looked at again by `checkDiffDisks` while no buffer holds the file; HEAD moved outside Penne (`vcs.BranchState.Commit`, polled) re-reads bases with `reloadDiffBases`, keeping the view's place. How lines end: `workspace.Endings` (in `workspace.File` and `vcs.Base`), told apart by `endingChange` |
| Detecting changes to files on disk | `workspace.StatFile` / `FileStamp` (two stamps differ: it changed) and `workspace.WatchFiles` for a set of files; directories and `.gitignore`s: `WatchSnapshot`. The tree watch (`treewatch.go`) runs them off the loop (ast-grep `one-file-stamp`). `settings.json` shares the `files.check` poll and applies changes through `settingsFileChanged` (`settingsfile.go`) |
| A file's definitions or fold ranges | the open file's `structureCache` (`structure.go`: `ensureStructure`, or `structureNow` for a reader that cannot wait for typing to pause); the project's `projectSymbols` (`quickopen_symbols.go`, one incremental pass; a pass out is never restarted, `running`; `#` takes an open file with unsaved changes from its `structureCache`, `unsavedStructureNow`). Both parse with the editor's language (`f.lang`, `languageFor`), never the path: `symbols.Inspect`/`Extract`, `symbols.Indexable`, `symbols.Generated`; kinds are `symbols.Kind*` and `symbols.TypeKind`. Any tree-sitter parse goes through `treeparse.Parse`. Fold ranges move with edits by `editor.ShiftFolds` until the next parse; `symbols.Fold` is `editor.Fold`. The diff view's symbol list (`diffsem.go` `symbolPicker`, over `semdiff.Symbol`) is a separate picker |
| An async result for one version of a file | capture the version, run `flatte.Latest`, and fold only while `s.files[path] == f` and the version still matches: `structureCache` is the reference, and `mdDoc` and `f.colors` do the same. A fourth such cache extracts a helper |
| The launcher's modes and ranking | `parseQuickQuery` is the one reader of the query's `>`, `@`, `#` and `:` (`quickOpen.symbolMode`); `quickRanker` is how a query ranks, which `rerank` runs off the loop and the snapshot runs at once; the cursor moves through `moveQuick`, which previews a symbol (ast-grep `quick-moves-preview`). Something new to search goes into `quickCatalog` (read on the loop at open; places to go are a `quickAction` with a kind and group) and is accepted in `quickAccept`; use history is `State.launched` (`rememberLaunched`, `launchBonus`). A switch setting flips through `flipSetting` (`switchField`), from Settings and the launcher alike |
| Opening a path from outside (Finder, `open -a`, a launch argument) | `openSystem` (`openfiles.go`): a folder switches workspace, a workspace file opens once `scanned()`, another file opens its `projectOf` project (or on its own when `canLeave` is false); queue launch files on `openOnScan` |
| Work off the loop | `flatte.Go` / `flatte.Latest`; a delay or debounce: `flatte.NewScope` + `ScopeEvery` (see `noteEditForAutoSave`, `reflowLater`). `Latest` cancels the read that is out, so it is for a user's refresh; a periodic read (a ticker, a listing per agent report) lets one in flight land: a flag set before the read and cleared first in its fold (`pollGitStatus`, `loadChangeSymbols`), never `Latest` straight from a ticker |
| A language server | `internal/lsp`: `Service` (one per workspace folder and language: process lifecycle, bounded restarts, text sync off the loop from `buffer.Text` snapshots), `ChangeBetween` and the UTF-16 conversions (`UTF16Column`, `ByteColumn`), `DecodeSemanticTokens`, the server table `Servers` (gopls, TypeScript/JavaScript, pyright, rust-analyzer, clangd, marksman, JSON, YAML, bash, Lua, zls; each with its `Install` command; `LanguageID` maps tsx/bash to LSP ids; `FindExecutable` also stats npm/Homebrew/cargo/pipx bin dirs; users: `languageServers` in settings wins). App side: `lsp.go` (services keyed by `serviceKey` (root, language): a file is served from its folder, `languageRoot` (the added folder holding it, else the workspace's root; a server rooted elsewhere loads it ad hoc, imports "not in GOROOT"); a file's requests go to `servingService(f)`, never a lookup by language; `syncLanguage` follows the tabs each `Handle`, moves a file whose folder changed and stops a removed folder's services (`stopGoneFolderServers`); switching workspaces cancels the services, `cancelLanguageServers`), `diagnostics.go` (`diagnostics`, `semanticTokens` and how they move with edits). A severity's color and noun: the `severities` table (`severityColor`, `severityInk`, `problemsCount`; ast-grep `one-severity-table`). Completion: `Service.Completion` (a `CompletionQuery`, after the version syncs; `CompletionTriggers`), app side `serverCompletion`/`completionTriggers` in `completion_lsp.go` (UTF-16 → bytes with `lsp.TextPos`/`TextPosition`, snippets read by `parseSnippet`). Tests: `withLanguageServer(lsptest.New())` (its `Completion` field answers requests; `CodeActions` see Quick fixes) Navigation: `Service.Definition` and `Service.References` also wait for sync; their locations keep UTF-16 ranges. |
| Definition and references pickers | `navigation.go` uses `kit.Popover`, `kit.ListRow` and `layout.Scroll` for definition choices and references grouped by file; navigate with `navigationKey`/`navigationMouse`, open through `openAt`; when no definition server is running, fall back to `projectSymbols`. `navigationBack`/`navigationForward` are the bounded history for Go Back/Forward (see "Where the caret was"). The word at the caret uses `wordRange`, over the shared identifier bounds `wordStart`/`wordEnd` (`completion.go`) and `buffer.WordRune` (also the editor's word moves and the diff's word tokens; ast-grep `one-word-rune`). |
| A source position's point in the code view | `paneView.cellOf` gives visible cells; `positionPoint` in `wrap.go` gives the same position in window points, including wrapping, folds, scaled Markdown rows and fractional scroll. Use it to anchor popovers instead of recomputing editor geometry. ; the anchor itself is `v.pointAnchor(id, x, y)` (`paneview.go`), an invisible 1×1 mark the popover's `Anchor` names (ast-grep `one-point-anchor`) |
| Diagnostic hover | `diagnostics_hover.go` uses `flatte.NewScope`/`ScopeEvery` for the 500 ms rest, the `severities` table for color/noun, and `kit.Popover` with wrapped messages and source/code. It clears on pointer leave, key input or wheel scroll. Problems taller than the room beside their line (`diagnosticRows`, in cells) go in a `layout.Scroll` the wheel over it moves (`glide`, `diagnosticWheel`). go in a `layout.Scroll` capped by `MaxH` |
| A coding agent's sessions | `internal/agent`: `Adapters` describes each provider's program, hook events, settings file and resume command; every hook posts to the shared `Receiver` (named by `termEnv`, with zmx shells reading its URL and terminal from `zmxHookEnv`/`agent.WriteHookFile`); `Event.Normalized` maps provider events into Claude Code's event model, and `Sessions.Apply` owns the state machine. App side: `agenthooks.go` handles connection, picker, hook status and event normalization; `agentMarks` maps session states to icons. `agentfiles.go` follows the selected session (`agents.selected`, `selectAgent`) in Files with `touchMarks`, `narrowNodes` and `placeName`. |
| A Files section header's branch and changed count | `sectionInfo` (`gitstatus.go`), read with the git status; colour stays the names' |
| Searching many files | `internal/search`: `Run` streams `Batch`es of hits for a `Query` (the find bar's `editor.SearchOptions`, include/exclude globs read as Files ▸ Hide's, `workspace.MatchUnder`) over files the caller lists, cancelled by its context. App side: `findfiles.go` (the pane; `searchFiles` lists the tree's files, so ignore rules are the tree's). A long list's rows: `listWindow`/`listSpacer`. Replacing across files: a `Hit` keeps its `editor.Match` and line, so `Searcher.ReplacementIn` expands regex groups apart from the text; `search.Locate` finds hits still where they were (`search.Replace` applies them to a `buffer.Text`); app side `findreplace.go` (`replacePicked`: open files through `viewForFile(f).ReplaceRanges` + `afterFileEdit`, others by `writeReplaced` (an `editOnDisk` edit refused unless the `workspace.StatFile` stamp still matches: `Result.Stamp`, `workspace.StampOf`); `researchFile` relists a file after it changes). The Find window (`findwindow.go`, an overlay over a `kit.Popover`) has a `searchState` of its own, drawn and replaced by the same code: shared code takes the `*searchState`, layout IDs go through `s.sid(sr, id)` ("findwin" for "search"), and async folds find their search with `s.searchOf` (by scope or job), so ⌘↩ moving the window's search into the pane (`keepFindResults`) keeps it streaming. Its preview is `findPreview` (a hit's `Before`/`After` lines, `search.Query.Context`; Find Files reads a file's start with `flatte.Latest`), drawn by `renderLine` |
| Changing a file no tab has, on disk | `editOnDisk` (`diskedit.go`): a `diskEdit` per file (`check` before reading, `change` from its `buffer.Text`, line endings kept), all read and changed before any is saved, under `withFileSystemLock` with saves and tree operations. Adapters: `lspDiskEdit` (a server's `TextEdit`s), `writeReplaced` (search hits). Never read and save by hand (ast-grep `one-disk-edit`) |
| A dependency tests replace (a process, a path, a clock…) | `State.deps` (`internal/app/deps.go`); pass a test option through `testState`, `launch`, `editing` or `openWorkspace` before the first frame |
| Markdown edited live | `internal/markdown`: `Parse` (text to a block model, fences highlighted) with a source map (`Doc.Runs`, `Doc.Marks`, `Block.End`) and pure `Render` (not used by the app since live editing replaced the preview; its table drawing is `markdown.DrawTable`/`TablePoints`, which the live editor uses); `internal/livemd`: the editing model — `Doc.Display` hides a line's markers off the caret's line and maps display bytes back to the source, `Carets` is the reveal rule, `Splice` keeps a decoration aligned with an edit, `Doc.Heading` resolves an `#anchor` through the cached `markdown.Doc.Headings()` list and `markdown.Slug`, the one slug rule for headings and links. Enter in a live list item continues or ends the list (`newline`/`listEnter` in `markdown.go` uses `markdown.ListMarker`, also used by the parser, with its 0–3 space bound; `editor.Indent` is a break's carried indent). The app draws a live line through `v.content` (`live.go`), keeps decorations in `openFile.live` (`syncMarkdown`: small files parse on the loop, larger ones use `flatte.Latest` with a version-checked fold), and `followLink` dispatches link targets (a `file.md#anchor` through `place.anchor` and `jump`) |
| A line as the view shows it | `v.lineText(i)`, `v.toDisp(i, src)`, `v.toSrc(i, disp)` (`live.go`): the source, or the display with Markdown markers hidden; `v.display(i)` is the whole display. Positions, rows and clicks go through these, never through `doc.Line` directly. In a window live headings are taller rows (`v.lineScale`, Flatte `Text.Scale` with `ScaleFrom` keeping the gutter); a pointer in the code view maps to its cell through `s.codeCell(m, origin)`, never `m.X`/`codeY` by hand. A line that is only a picture shows it under the line (Flatte `Text.Below`, `v.pictures()`, loaded by `syncMarkdownImages` in `mdimage.go` with the preview's limits); rows' real heights (`v.rowHeight`, `pictureRoom`) drive `ensureVisible`, pages and `lastTop` (`fitsFrom`, `topShowing`, `linesFitting`; wrapped: `wrapFits`, `wrapTopShowing`) |
| Live Markdown in the UI font (proportional prose) | `prose.go`: `v.prose()` (a window's live tab that measures, unless `editor.markdownFont` is code), `v.proseLine(i)` (not code or a table's/HTML source), `measureLine` (the display's bytes at points through `s.measure`, Flatte's `LayoutEvent.MeasureProse`; bold/italic/inline code from the line's runs), `proseRow` (a row's `layout.ProseLine` for `Text.Prose`), `proseCell` (a click's nearest column). Such a tab always wraps (`softWrap`), by points (`editor.Tabs.WrapX`). Positions across a row: `rowCell`/`atRowCell` (grid columns: carets, clicks; Flatte places them) and `rowX`/`atRowX` (the caret's goal moving up and down, in 1/`goalUnit` of a code column, points on prose). Never count a prose row's cells as its width |
| A diagram under a Markdown `mermaid` fence | `mermaid.go`: `livemd.Line.Diagram` (the fence's source, on its last line), `renderDiagram` (go-mermaid SVG, the note fill patched, rasterized at `diagramDensity` in `diagramInkOf` a palette; size limits), `s.diagrams` keyed by source and colours (so it never goes stale; no version check), started by `syncDiagrams` from `syncMarkdown` while the caret is off the fence, folded by `foldDiagram` only while still kept; `v.diagram(i)` / `diagramNode` / `diagramRoom` feed `v.pictures()` and `pictureRoom` (a failed parse: one `ColorDanger` line). A picture drawn at N pixels a point: `markdown.Picture(img, alt, N)` |
| Resolving a local Markdown link | `markdownFileReference` (`internal/app/markdown.go`) returns the decoded name, tab path and disk path; keep link resolution on this shared path |
| A path relative to a root it lies in | `within(root, path)` (`internal/app/open.go`): the slash-separated relative path, or false outside the root (ast-grep `within-root`) |
| A view's visible and total lines | `s.glideLines(view, content)` (`internal/app/glide.go`), including fractional window lines; use it in Handle for page sizes instead of redoing rect arithmetic. A view that draws only the rows in view records its height in `adoptLayout` and reads that (the tree's `SetHeight`, the Outline's `measureOutline`); never `glideLines` while drawing (ast-grep `no-last-frame-view`) |
| Lines with folds | a pane's visible lines: `paneView.visibleLines`, `advance`, `lastTop`, `lineAtVisible` (`internal/app/folds.go`); a range in file lines must go through them, or the lines past a fold are missed |
| Lines hidden whole for something shown in their place (a drawn mermaid fence, a table) | `editor.View.SetCollapsed`/`Collapsed`: outside the folds (Fold All, chevrons ignore them), `Reveal` drops one; Penne sets them each sync (`collapseDrawn`, `internal/app/mermaid.go`, anchored by `drawnAnchor`, the caret rule `editingDrawn`); `enterCollapsed` walks the arrows in; a press on what is drawn enters it (`clickDiagram`) |
| A Markdown table in the live editor | `livemd.Line.Table` (the block, on its last line); `mdtable.go`: `v.table(i)` under the collapsed table's anchor, `tableNode` (`markdown.DrawTable`, `internal/markdown/table.go`: a rounded frame on the code fill `markdown.CodeFill` (also inline code's and a code band's), the header tinted, hairlines between cells, padded rows of one height; in prose its columns measured by `Options.Measure`, the window's prose measure, at `Options.TextPoints`; else in the code face, `Options.CodeFace`, columns as grid cells; a wide table keeps its frame at the view's width and clips inside it), `tableRoom` (`markdown.TablePoints`), `tableLineAt` (a press onto the row's source line through `markdown.TableRow`, the same geometry), `tableFirstLine` (an anchor that is the table's own first line shows nothing); fed through `v.pictures()`/`pictureRoom`/`hasBelow` like pictures and diagrams. Window only: a terminal shows the source |
| Lines after an edit | `editor.Edit`'s `Delta` and `Moved` (`internal/editor/doc.go`); each caller decides what of its data stays on the lines an edit replaced (ast-grep `edit-delta`) |
| Completion (suggestions) | the contract `completion_types.go` (`completionSource`, `completionItem`, `textEdit`); `(*State).completionSources(f, pos)` lists a file's sources (a language server's goes first and alone; Markdown's `markdownSource` in `completion_md.go`: link paths from the tree's files, `#anchor`s from `markdown.Doc.Headings()` of the target resolved by `markdownFileReference`, fence languages from `syntax.Languages`; else the words fallback `wordsSource`), `completionTriggers` their trigger characters. Where the text completed starts: `completionStart` (the word, or Markdown's `markdownCompletionAt` spot), never `wordStart` alone. Fence completion uses `markdown.FenceInfoStart` (the parser's `openFence` rule) and the prior live `Line.Code`; missing or ambiguous state goes through `markdown.FencedCodeAt`. `completion.go` owns the popup: `askCompletion` (off the loop, latest wins by `seq`), `followCompletion` (each `Handle`: filter by the word, re-ask when incomplete, close), `completionKey`/`completionMouse`, `acceptCompletion` (one undo step through `editor.View.ReplaceEach`), `completionView` (a `kit.Popover` anchored to a mark at the caret, `caretPoint`) |
| A snippet's tab stops (`$1`, `${2:x}`, `$0`) | `parseSnippet` (`snippet.go`: text and `tabStop`s; a repeated `$n` shows its placeholder) on `completionItem.stops`; accepting starts a `snippetSession` (`startSnippet`, `snippetKey` Tab/⇧Tab/Esc, `followSnippet` ends it when the caret leaves the stop or the insertion is undone). Ranges that move with edits: `editor.Mark` (`View.SetMarks`, `Marks`, `SelectMarks` selects linked ones and makes them grow as typed into); the other stops draw as find matches through `lineSelections` |
| Quick fixes (code actions, ⌥↩) | `internal/lsp/codeaction.go`: `Service.CodeActions` (a `CodeActionQuery`, problems sent as published via `Diagnostic`'s kept wire form), `ResolveCodeAction` (lazy edit), `ExecuteCommand`; a server's `workspace/applyEdit` arrives as `EventApplyEdit` with `Reply`. App side `quickfix.go`: `askQuickFixes`, `codeActionQuery` (selection, else the caret's problem or the line's first), the list (`quickFixView`, a `kit.Popover` at `caretPoint` as wide as its titles; fixes and refactors, then Penne's own, then source actions (`lsp.CodeAction.Source`) under the `moreActions` caption), `applyWorkspaceEdit` (files no tab has are written first, by `editOnDisk` with `lspDiskEdit`; only when all of them are saved do the open files change, one undo step each through `ReplaceEach`, refused when stale by `editStale` or edited while the disk was written; a failure names files already changed on disk). Penne's own actions (listed first): add a source to `penneFixes()` (`serverInstallFixes` offers a missing server's `lsp.Server.Install`; `unusedImportFixes` removes a Go import the compiler calls unused, `unusedImportRemoval`); an edit to one open file as one undo step: `replaceInFile`. The server's actions are ranked by `fixTier` (preferred, fixes, organize imports/fix all when the caret's line has a problem, refactors, then the rest under More Actions). A command that needs the loop while it runs goes in a plain goroutine + `fx.Send`, not `flatte.Go` (the test driver's Settle waits on Go work). Tests: lsptest's `CodeActions`, `Resolve`, `ExecuteCommand`; snapshot `-lsp -quick-fixes` |
| A list popup or dialog (completion, Go to file, a quick fix, the Find window) | `kit.Popover` with `Rows []kit.ListRow`: the kit sets the inset, the rounded selection, the fonts and colours. Code rows: `ListRow.Code` (the theme's code font), a signature in `ListRow.Detail` (one column across the rows, cut before the name); `Footer` for documentation or a hint, `Field` for a query, `Empty`, `ListRow.Group` for captions. A dialog (`findwindow.go`): `Header` for the mode switch, status and actions, `Children` for its field lines (a hairline parts them from the list), `ListRows` to hold the list N rows tall (no spacer padding; the app scrolls and passes the rows shown), `Preview` for the picked item's lines past a hairline. Penne passes content and state only: no padding, colours or fonts at the site |
| A list popup's selection and scrolling | use `listScroll` (`listscroll.go`): `move(n, count)` the selection, `reveal(row, visible)` keeps its row shown, `wheel(m, rows, visible)` scrolls without moving it. Completion, quick fixes, the definition/reference picker, the launcher, Language, fonts, branches and the diff's symbols and the Find window use it (ast-grep `one-list-scroll`) |
| A launch from Penne.app (Finder, Dock) vs a terminal; the login shell's environment | `appLaunch`, `appRoot`, `prepareAppLaunch` (`cmd/penne/launch.go`): bundle executable, no project argument, and a `-psn_` or no terminal (stdin not a TTY, `TERM` unset); opens `restore.LastRoot` (the session's `Last`, set by every save), else `app.NewWithoutFolder`: `State.noFolder` asks Open Folder at `Init` and scans, watches and keeps nothing until `switchWorkspace` clears it. `internal/shellenv`: `Import` (login, interactive `$SHELL`, 3s, `FallbackPath` on failure), `Read`, `Changes`; state folder: `app.StateDir` |
| Context menu items | `action(act, arg, label)` and a case in `act` (`contextmenu.go`) |
| IDs of panes and rows | `s.id`, `paneOf`, `rowOf` |
| Window options (app and snapshots) | `WindowOptions()` (`windowopts.go`): size limits, hidden title bar, the shipped fonts; tests set only Width/Height/Theme on it (ast-grep `window-options-from-app`) |
| GitHub issue reports and fatal crash logs | `buildReportURL` (`report.go`) builds a review-first issue-form URL, scrubs home and external paths, orders Penne frames before Flatte frames, and caps the escaped URL; the app sends it only through `openURL` (`contextmenu.go`). `ConfigureCrashOutput` (`panic_crash.go`, called by `cmd/penne`) keeps the latest five runtime crash logs; `offerPreviousCrash` offers each non-empty unmarked log once and reuses `revealOnDisk` for Finder. Forms live in `.github/ISSUE_TEMPLATE`; field `id`s are URL prefill keys. Flatte has `MenuRoleSettings` but no Help role, so Help items use the ordinary role. |
| Whole-line edits (duplicate, delete or move lines, every occurrence, a column) | the editor's `lineops.go`: `Duplicate`, `DeleteLines`, `MoveLines`, `SwapLines`/`SwapBlocks` (a block past its neighbour, the blank lines between staying), `SelectAllOccurrences`, `SelectColumns`; an operation that chooses its selections goes through `applyPlaced`, so the history's after-snapshot holds them. App side `lineops.go` binds them; an ⌥-drag in the code selects a column (`columnDrag`) |
| A selection by syntax (Extend/Shrink Selection, the statement Move Statement moves) | `symbols.Next`/`Prev` (a `Stepper` over one parse: the word, the tree's nodes, the line, the paragraph, the file) and `symbols.MoveStatement`; app side `selectionsteps.go` parses off the loop and makes the step only if the caret and text are still where they were, presses made meanwhile queue |
| A one-line prompt (Rename) | `prompt.go`: `overlayPrompt`, a `kit.Popover` with a `Field` under the title bar (`pickerAnchor`), its hint in the `Footer`. Something the launcher can do is a launcher mode instead: Go to Line is `openQuickMode(quickLine)` (":"), Go to Symbol `quickProjectSymbols` ("#"), Recent Files the launcher before a query (`openQuick`); `quickPrefixes` types the mode's prefix |
| Parameter info, Quick Documentation | `docinfo.go`: `askDocInfo` asks the server (`Service.SignatureHelp`, `Service.Hover`), parses the documentation off the loop (`docTextOf`: Markdown, or plain text as paragraphs) and shows it in a `kit.Popover` at `caretPoint` until the next key, click or caret move, drawn by `markdown.Blocks` (a page's blocks without its margins); as wide as what it says and kept inside the code view, scrolling (`glide`, `docInfoMouse`) when taller than the room beside the caret. A signature's active parameter is `lsp.Parameter.Start`/`End`, bytes of the label |
| A source action or edit at a chord (Reformat, Optimize Imports, Rename) | `sourceactions.go`, `prompt.go`: `Service.Formatting`, `CodeActions` with `Only`, `Service.Rename`, applied through `resolveAndApply` (the quick fixes' too: resolve when the action has no edit or command, then `applyCodeAction`) or `applyWorkspaceEdit`; requests are bounded by `quickFixTimeout`. Whether a server offers a request: `served` (`internal/lsp/client.go`) over its capability |
| Where the caret was (Go Back/Forward, Recent Locations) | the history in `navigation.go`: never record by hand — `followNavigation` (run around each `Handle` and when a pending `jump` lands) compares the caret with `navigationWatch` and records file changes, `openAt` jumps (it sets `asked`) and far moves after a command, press or overlay; edits never count. `rememberPlace` coalesces and caps, `shiftNavigation` moves places with edits, `navigateSteps` walks both stacks (dropping deleted files); Recent Locations is the navigation popup's `navigationLocations` kind |
| A block comment | `syntax.BlockComment(language)` for the delimiters; `toggleBlockComment` (`blockcomment.go`) wraps the selection, or takes them off |
| Tests | `internal/app/helpers_test.go`: a State only through `testState` (or `launch`, `editing`), which keeps it off your real files; tests that relaunch share `dir := withState(t)` via `stateAt(dir)`; `t.Parallel()` unless the test uses `t.Setenv`, a real PTY or timing (say why). Also `editing`, `launch`, `gitWorkspace`, `freshSettings`, `withTerminal`; input `key`, `cmdKey`, `typeText`, `clickXY`, `nth`, `clickText`; reading the frame `frameText`, `textPos`, `textAt`. Settings file fixtures use `readFile`, `writeSettings`, and `loadSettingsForTest` (the latter parses through `readSettingsFile`). A helper a second test file needs moves there. Waiting for another goroutine, a process or a socket: `internal/testwait` (`Recv`, `RecvOK`, `Until`; one 10 s deadline that only bounds a hang), never a short `time.After` (ast-grep `test-deadlines`); the app's `waitFor` settles the driver as it waits |

`golangci-lint run ./...` must report 0 issues. Copy-paste in new code is
caught by `golangci-lint run --new-from-rev=origin/main --enable-only dupl ./...`,
and patterns this project has already removed once by `ast-grep scan`
(rules in `.ast-grep/`).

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
