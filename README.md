# moreco

Keep your monorepo's editor configuration (`.vscode/launch.json`,
`.vscode/tasks.json`, …) in a private git repo and restore it into any clone
or git worktree. Files are stored byte for byte, so comments and formatting
survive; pulling merges with local edits like git does.

Status: early but usable: `init`, `link`, `pull`, `push`, `status`,
`diff`, `resolve`, `hook install`. See [docs/design.md](docs/design.md).

## Install

**Linux and macOS:**

```bash
curl -fsSL https://raw.githubusercontent.com/bruno-brant/moreco/main/install.sh | sh
```

**Windows** (PowerShell):

```powershell
irm https://raw.githubusercontent.com/bruno-brant/moreco/main/install.ps1 | iex
```

The scripts download the latest [release](https://github.com/bruno-brant/moreco/releases)
for your OS and CPU, verify its checksum, and put `moreco` on your PATH:

- Linux and macOS: in `~/.local/bin`, adding it to your shell's startup file
  (`.bashrc`, `.bash_profile` on macOS, `.zshrc`, fish's `conf.d`, or
  `.profile`) if it isn't on PATH yet.
- Windows: in `%LOCALAPPDATA%\Programs\moreco`, added to your user PATH.

Open a new terminal afterwards. Run the same command again to upgrade. To
change what they do, set these first:

| Variable | Effect |
|---|---|
| `MORECO_VERSION` | install this version (e.g. `v0.1.0`) instead of the latest |
| `MORECO_INSTALL_DIR` | install here instead |
| `MORECO_NO_MODIFY_PATH=1` | leave PATH and startup files alone |

For example, `curl -fsSL …/install.sh | MORECO_VERSION=v0.1.0 sh`, or
`$env:MORECO_VERSION = 'v0.1.0'` before the PowerShell line.

Or download an archive from the releases yourself, or build with Go:

```bash
go install github.com/bruno-brant/moreco/cmd/moreco@latest
```

Shell completion: `moreco completion bash|zsh|fish|powershell --help` says
how to install it.

## Quick start

```bash
cd ~/src/my-monorepo
moreco link git@github.com:you/my-configs.git   # an empty private repo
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

By default moreco syncs everything in the `.vscode` folders of the
repository, except the C/C++ extension's caches (`ipch`, `*.db`). `moreco config --edit` changes that, for
every clone and worktree of the project. It takes `include` and `exclude`
patterns:

```yaml
include:
  - "**/.vscode/**"
  - "**/.idea/runConfigurations/*.xml"
exclude:
  - legacy                        # a folder: everything in it
  - "**/.vscode/settings.json"
```

Projects can live in different stores, say work and personal ones: link
each to its own with `moreco link <store-remote>`. moreco records the
choice in the project's git config (`moreco.store`), so every command, in
every worktree, uses the right store. On a new machine, linking again is
all it takes. A plain `moreco link` with several stores on the machine asks
which one a new project goes to.

Folders of dependencies, build output and caches (`node_modules`, `vendor`,
`.venv`, Rust's `target`, ...) are skipped unless a pattern names them, as
`tools/vendor/.vscode/launch.json` does.

Development: see [CONTRIBUTING.md](CONTRIBUTING.md). Commits use
[gitmoji](https://gitmoji.dev).
