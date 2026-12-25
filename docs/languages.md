# Add a language in five minutes

A language is a folder of files. Penne's own are in
[`internal/lang/languages`](../internal/lang/languages); yours go beside your
settings file, in `languages/<name>/`. Settings ▸ Languages ▸ **Languages
folder** makes the folder and shows it. No build and no restart: a file
applies as you save it.

## 1. Say what it is

`languages/brew/language.json`:

```jsonc
{
	"name": "Brew",
	"extensions": [".brew"],
	"comments": {"lineComment": "%", "blockComment": ["%{", "%}"]},
	"indentationRules": {"increaseIndentPattern": "\\bdo$"}
}
```

Comments and trailing commas are allowed. That is enough to comment lines,
close brackets and quotes, and indent. The keys for comments, brackets, pairs
and indentation are those of VS Code's `language-configuration.json`, so you
can paste one from an extension.

## 2. Colour it

Penne has about 200 [tree-sitter](https://tree-sitter.github.io) grammars. If
one reads your language, name it, and its colours come with it:

```jsonc
	"grammar": "ruby"
```

A folder called as a grammar uses that one. To change the colours, add
`highlights.scm`. It replaces the query there is; start it with `; extends` to
add to it instead:

```scheme
; extends
((identifier) @keyword (#eq? @keyword "brew"))
```

`folds.scm` says what folds, in the same way (`(block) @fold`). Without it,
indentation does.

## 3. Give it a language server

```jsonc
	"server": {
		"command": "brew-language-server",
		"args": ["--stdio"],
		"install": "npm i -g brew-language-server"
	}
```

Penne runs the command as you, so only your own folder can name one: a
project cannot.

A file can have several servers. Describe the other in a folder of its own,
whose name begins with `_` when it is no language, and name that folder in
each language it helps with:

```jsonc
// languages/_spell/language.json
{
	"server": {
		"label": "Spelling",
		"command": "spell-language-server",
		"for": ["diagnostics", "codeActions"],
		"when": {"files": [".spell*"]}
	}
}
```

```jsonc
// languages/go/language.json
{"alsoServers": ["_spell"]}
```

Their answers are joined: `for` says what each is asked for, and one that is
slow or gone leaves the others' as they were. One of them formats, the
language's own unless you choose another in Settings.

## Change a language Penne has

Make a folder with its name (`languages/go/`) and write only the keys to
change. Each replaces Penne's whole; `null` takes it away:

```jsonc
{
	"templates": {"p": "fmt.Println($1)$0"},
	"testFiles": ["*_test.go", "*_check.go"]
}
```

## If something is wrong

A mistake is left out and the rest still works. Settings ▸ Languages lists
each one with its file and line; **Open** goes there.

## Every key

| Key | What it says |
|---|---|
| `name` | The name people see |
| `extends` | Another language to take every key from that this one does not give, but for its name and files: `"typescript"` for a dialect of it |
| `extensions`, `filenames`, `filenamePatterns` | Its files: `".brew"`, `"Brewfile"`, `"brew.*"` |
| `aliases` | Other names, for fences in Markdown |
| `grammar` | The grammar that reads it, when it is not called as the folder |
| `languageId` | Its name to language servers, when it is not the folder's |
| `comments` | `lineComment`, `blockComment` |
| `brackets` | A line that ends in an opener is followed by a deeper one; the closer goes back |
| `autoClosingPairs`, `surroundingPairs` | What is closed as you type (`notIn` `"string"`, `"comment"`), and what typing it wraps a selection in (the same, unless given) |
| `indentationRules` | `increaseIndentPattern`: other lines followed by a deeper one |
| `folding` | `offSide`: a block ends with its last indented line, not at one that closes it |
| `indent` | `tabsOnly`, or the `spaces` of a level where your settings say tabs |
| `strings` | `endOnLine`: strings end on their line; `multiline`: what opens one that does not; `backtick`: `"raw"` or `"template"`; `single`: an apostrophe quotes a string; `regex`; `preprocessor` |
| `keywords` | Words a line may end with: Enter after one starts a new line, whatever is suggested |
| `tags` | Its text holds `<tags>`: Surround With offers one |
| `templates`, `postfixTemplates` | Live templates by abbreviation (`$1`, `${2:default}`, `$0`), and those after an expression and a dot (`$EXPR`) |
| `surroundTemplates` | Surround With's choices: `label`, and a `body` with `$EXPR` |
| `testFiles` | Names of files that hold tests: `"*_test.go"` |
| `server` | Without a `command`, what is given changes the server Penne has for it: `{"server": {"args": ["-v"]}}`. `command`, `args`, `settings` (what it is told when it asks), `sectionedSettings`, `init` (its `initializationOptions`), `install`, `label`, `about`, `needsNode`, `needsProject`, `addCalls`, `organizeImportsOnSave`, `movesFiles` (it changes the imports of what moves in Files, so it is started for that: `"files"`, or `"folders"` when it does so for a whole folder alone); and for one beside another, below |
| | `for`: what it is asked for, all it offers unless given: `diagnostics`, `completion`, `hover`, `signatureHelp`, `codeActions`, `formatting`, `definition`, `references`, `rename`, `symbols`, `highlights`, `links`, `colors`, `semanticTokens`, `inlayHints` |
| | `when`: it runs where the project has one of the `files` in the file's folder or one above, and one of the `packages` in its `node_modules` (both, when both are given) |
| | `fixAll`: the kind of code action that fixes all it can in a file, for fixing on save; `watch`: files it is told of when they change (`"**/.spellrc"`) |
| `alsoServers` | Folders whose server answers for its files too, beside its own: `"_eslint"`, `"_tailwindcss"` |
| `serverChoices` | Other servers to choose in Settings: `about`, and `others` with an `id`, a `label` and a `server` |
| `node` | An open file of it means the project runs on Node.js |

VS Code's other keys are accepted and not used (`wordPattern`,
`onEnterRules`, `folding.markers`, `decreaseIndentPattern`…). Patterns are Go's regular
expressions, which have no lookahead.

## Add it to Penne

Put the folder in `internal/lang/languages` and run

```bash
go test ./internal/lang ./internal/syntax -run 'Folder|LanguageFolders' -v
```

which checks its files and prints what each language still lacks. Then send a
pull request.
