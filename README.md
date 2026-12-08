# moreco

Keep your monorepo's editor configuration (`.vscode/launch.json`,
`.vscode/tasks.json`, …) in a private git repo and restore it into any clone
or git worktree. Files are stored byte for byte, so comments and formatting
survive; pulling merges with local edits like git does.

Status: early but usable: `init`, `link`, `pull`, `push`, `status`,
`diff`, `resolve`, `hook install`. See [docs/design.md](docs/design.md).

Install a binary from the [releases](https://github.com/bruno-brant/moreco/releases),
or with Go:

```bash
go install github.com/bruno-brant/moreco/cmd/moreco@latest
moreco init git@github.com:you/my-configs.git   # an empty private repo
cd ~/src/my-monorepo && moreco link
moreco push          # save .vscode files to the store
moreco hook install  # new worktrees pull automatically

git worktree add ../my-monorepo-feature
# moreco: restored 2 file(s) from the store (my-monorepo)
# ...with absolute paths pointing at the new worktree
```

Absolute paths to any worktree of the repo are stored as `{{moreco:root}}`
and expanded on pull. Like git, `push` refuses when the store has changes you
haven't pulled, and `pull` merges them into your local edits; conflicts get
git-style markers, then `moreco resolve`. `moreco diff` shows your local
edits since the last sync; `moreco diff --store` shows what a pull would bring.

Development: see [CONTRIBUTING.md](CONTRIBUTING.md). Commits use
[gitmoji](https://gitmoji.dev).
