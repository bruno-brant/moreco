# moreco — design

moreco keeps per-repository editor configuration (starting with VS Code's
`.vscode` folders) in a private git repository
of your own, and restores it into any clone or worktree of the project.

## Problem

- `git worktree add` does not bring untracked/ignored files, so `.vscode/` is
  missing in new worktrees. Symlinking breaks on absolute paths that point at
  the main checkout.
- Settings Sync covers user settings only, never workspace files.
- Monorepos have many application roots, each with its own `.vscode/`, so the
  set of files to carry around is large and easy to lose track of.

## Principles

- **Files are opaque.** moreco never parses managed files. They are stored and
  restored byte for byte, so comments, formatting and key order (JSONC is the
  native format of these files) always survive. The only transformation is
  path tokens (below), which is plain text substitution.
- **Git-like semantics.** `push` refuses when the store has moved on; `pull`
  merges into local edits instead of overwriting them.

## Concepts

**Store** — a git repository you control (e.g. a private GitHub repo), cloned
locally to the user cache directory (`~/.cache/moreco/store` on Linux;
override with `$MORECO_STORE`). The clone is a disposable cache: every
command resets it to the remote first, and a push that loses a race is rolled
back. A lock file next to it serializes concurrent runs (e.g. two worktree
hooks). It holds configuration for many projects,
one folder per project, mirroring the project's tree:

```
store/
  moreco.yaml                      # manifest
  my-monorepo/
    .vscode/launch.json            # repo root
    apps/api/.vscode/launch.json
    apps/web/.vscode/tasks.json
```

**Manifest** (`moreco.yaml`) maps repositories to store folders and lists the
globs of the files each manages (`include`) and leaves alone (`exclude`):

```yaml
repos:
  - folder: my-monorepo
    remotes: [github.com/acme/my-monorepo]   # normalized remote URLs
    rootCommit: 3f2a…                        # identity check / fallback
    include: ["**/.vscode/**"]                # the default: all of .vscode
    exclude: ["**/.vscode/ipch", "**/.vscode/*.db", "**/.vscode/*.db-*", "legacy"]
```

moreco v0.1 called `include` `files`; that name is still read, and written
back as `include`. `moreco config` shows a project's `include` and `exclude`,
and `moreco config --edit` edits them in the user's editor (git's), checks
them, and commits them to the store.

Matching a checkout to a folder: a listed remote wins (and its root commit
must agree, catching a URL reused for another project); otherwise the root
commit alone (the checkout's remotes can then be added with `moreco link`).
Shallow clones report no root commit, since their history is cut.

Repository identity is the normalized remote URL (`git@github.com:x/y.git` ≡
`https://github.com/x/y`), with the root commit hash
(`git rev-list --max-parents=0 HEAD`) as a stable cross-check: it is the same
in every clone, fork and worktree. Several remotes may point at one folder.

**Path tokens** — on push, occurrences of the absolute root path of *any*
worktree of the repository are replaced with `{{moreco:root}}`; on pull, the
token is expanded to the current worktree's root. Matches must be whole path
prefixes (`/src/app` does not match `/src/app2`). Windows roots also have
`{{moreco:root:win}}` (backslashes) and `{{moreco:root:json}}` (escaped
backslashes) forms, matched case-insensitively. This fixes configs that hard-code the main checkout.
(Prefer `${workspaceFolder}` in the files themselves where VS Code supports it;
moreco leaves VS Code variables untouched.)

## Worktree state

Each worktree records, in `.git/moreco-state.json` (per-worktree for linked
worktrees, via `git rev-parse --git-path`):

- the store commit it last synced with;
- which files are currently conflicted.

The merge base for each file is the store's content at that commit
(`<commit>:<folder>/<file>`), read from the store's git history, so the state
file stays tiny.

**Which files are managed** — files under the worktree matching an `include`
glob and no `exclude` glob (an exclude matching a directory covers everything
in it), except:

- files the project's own git tracks (already shared; moreco reports them as
  skipped);
- anything under `.git` or a nested checkout (a directory with its own
  `.git`, e.g. worktrees kept inside the main checkout);
- anything under a directory that holds other people's code, build output or
  caches: one tagged with `CACHEDIR.TAG` (Rust's `target`), a Go module
  cache (`GOPATH/pkg/mod`, inside the repository when GOPATH is), or one of the
  names tools use, such as `node_modules`, `vendor`, `.venv`/`venv`,
  `__pycache__`, `.gradle`, `Pods`, `.dart_tool`, `_build` and `.terraform`
  (`skipDirs` in `internal/worktree`). Generic names a project might use for
  its own code, like `build` or `deps`, are not skipped. An `include` glob
  can still reach into such a directory by spelling its name at its
  position: `tools/vendor/.vscode/launch.json` does, `**/.vscode/launch.json`
  doesn't.

Files in the store that the globs no longer select are removed from it by the
next `push`.

## Commands (v1)

| Command | Behaviour |
|---|---|
| `moreco link [<remote>] [--name]` | Register the current repo in a store's manifest, cloning the store first if needed, and record the store in the repo's git config (`moreco.store`). Without a remote: the store already listing the repo, the only one, or a prompt. `moreco init <remote>` (deprecated) only clones. |
| `moreco config [--edit]` | Show, or edit in the user's editor, the project's `include` and `exclude` globs. |
| `moreco pull [-a]` | Fetch the store and bring managed files up to date, merging with local edits. Ignored files are counted; `--all` lists them. |
| `moreco push [-a] [-m MSG]` | Copy managed files into the store, commit, push. Ignored files are counted; `--all` lists them. |
| `moreco status [-a]` | Per file: changed locally and/or in the store since the last sync. Files moreco leaves alone (tracked by the project's git, symlinks) are only counted; `--all` lists them. |
| `moreco diff [--store] [PATH...]` | Unified diff of local edits since the last sync (what `push` sends), or with `--store` of the store's changes (what `pull` brings). Paths shown as in this worktree; output applies with `git apply`. |
| `moreco resolve <file>` | Mark a conflicted file resolved. |
| `moreco hook install` | Install a `post-checkout` hook that pulls into new worktrees. |
| `moreco completion <shell>` | Print a completion script for bash, zsh, fish or PowerShell. |

### push — like `git push`

1. Refuse if any managed file is conflicted or still contains conflict markers.
2. Fetch the store. If this project's folder differs from what it was at the
   recorded sync commit, refuse: *run `moreco pull` first* (non-fast-forward).
   Pushes by other projects sharing the store do not count. A worktree that
   never synced may only push into an empty folder.
3. Copy every managed file (path tokens applied) into the project's store
   folder. A managed file that was synced before and is now gone locally is
   deleted from the store.
4. Commit (message names repo, branch, machine) and push. If the push races
   with another push, go back to step 2.
5. Record the new sync commit and contents.

### pull — three-way merge

For each file, with `base` = content at last sync, `ours` = file on disk,
`theirs` = file in the store:

| Situation | Result |
|---|---|
| ours = base | take theirs (write, or delete if gone from the store) |
| theirs = base, or ours = theirs | keep ours |
| both changed | `git merge-file ours base theirs` (line-based, like git) |
| deleted on one side, changed on the other | conflict |
| new on both sides, different | merge against an empty base |

A clean merge is written to disk. A conflict writes git-style markers into
the file — VS Code shows its merge-conflict actions (Accept Current / Incoming
/ Both) in any file — and marks it conflicted until `moreco resolve`. The file
is not valid JSONC while the markers are in it, exactly as with git.

Files moreco created and you never edited are deleted when they disappear
from the store; edited ones are reported instead.

Managed paths that are links -- a symlinked file, or a file in a linked folder
such as a `.vscode` symlinked to a shared folder (junctions too, on Windows)
-- are left alone, and `push`, `pull` and `status` report them as skipped.
Writing through the link would change the shared file for every worktree that
links to it, which is the problem moreco replaces; and `push` keeps the
store's copy rather than treating the link as a deletion.

### hook

`moreco hook install` adds a marked block to the repository's
`post-checkout` hook. Hooks live in the shared git directory, so one install
covers every worktree of the repo.

- `git worktree add` runs `post-checkout` in the new worktree with an
  all-zero previous HEAD; the block only calls `moreco hook post-checkout`
  then, so branch switches cost nothing. A fresh worktree has no local
  edits, so this pull cannot conflict.
- The block calls the moreco binary by the absolute path it was installed
  from, falling back to `moreco` on `PATH`, and does nothing if neither
  exists.
- It never fails the checkout: if the store is unreachable it prints a
  warning (run `moreco pull` later) and exits 0. Credential prompts are
  disabled. Unlinked repositories are ignored silently.
- An existing shell hook is kept: the block goes right after its shebang (so
  a later `exit` cannot skip it) and `moreco hook uninstall` restores the
  original. A non-shell hook, or a `core.hooksPath` outside the git
  directory (e.g. a committed `.husky/`), is left alone and moreco prints
  the block to add by hand.
- git exports variables such as `GIT_DIR` and `GIT_INDEX_FILE` to hooks;
  moreco strips them from its own git calls so store commands never act on
  the project.

## Deferred

- **Inheritance.** A shared base for many app roots. Cheapest form that keeps
  files opaque: whole-file fallback (an app root without its own `launch.json`
  gets `_base/.vscode/launch.json`). Key-level merging would require a
  comment-preserving JSONC editor (e.g. `github.com/tailscale/hujson`) and is
  out of scope for now.
- **Secrets.** Files may contain secrets if `.env`-like globs are added; the
  store is only as private as its remote. Encryption (age/sops) later.

## Build order

1. ✅ Store + manifest + repo identity (`internal/store`, `internal/manifest`,
   `internal/repoid`), with `moreco init`, `link` and `info`.
2. ✅ Path tokens (`internal/pathtok`).
3. ✅ Worktree state and the three-way file merge (`internal/worktree`,
   `internal/textmerge`).
4. ✅ CLI: pull, push, status, diff, resolve (`internal/ops`, `internal/udiff`).
5. ✅ `hook install` / `uninstall` (`internal/hook`).
