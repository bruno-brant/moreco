# Contributing

## Development

```bash
go test ./...   # needs git on PATH
```

CI runs gofmt, `go vet`, a `go mod tidy` check, and the tests on Linux
(with `-race`), macOS and Windows.

## Commit messages

Commits use [gitmoji](https://gitmoji.dev): an emoji for the intention,
then a short imperative summary.

```
<emoji> <Summary in the imperative, no trailing period>

<optional body: what and why, wrapped at ~72 columns>
```

For example:

```
✨ Add moreco diff
🐛 Keep line endings byte-exact in the store clone
📝 Document the worktree hook
```

Use the emoji character (✨), not the `:sparkles:` shortcode, so `git log`
reads the same in a terminal as on GitHub. One commit, one intention: if you
need two emojis, it is probably two commits.

The ones this project uses most:

| Emoji | Use for |
|---|---|
| ✨ | New feature |
| 🐛 | Bug fix |
| 🚑️ | Critical hotfix |
| ♻️ | Refactor (no behaviour change) |
| ✅ | Add, update or fix tests |
| 📝 | Documentation |
| 👷 | CI / build system |
| 💚 | Fix a failing CI build |
| 🔧 | Configuration files |
| ➕ / ➖ | Add / remove a dependency |
| ⬆️ | Upgrade a dependency |
| 🔥 | Remove code or files |
| 🚚 | Move or rename files |
| 🎨 | Code structure or formatting |
| ⚡️ | Performance |
| 🔒️ | Security |
| 💥 | Breaking change |
| 🔖 | Release / version tag |

See [gitmoji.dev](https://gitmoji.dev) for the full list.

## Pull requests

Pull requests are squash-merged: the PR title becomes the commit subject on
`main` (with the PR's commit messages as the body). So the PR title follows
the same gitmoji format, and it is what decides the next version.

## Releases and versioning

Releases are automatic. On every push to `main`, the Release workflow looks
at the commits since the last `vX.Y.Z` tag and picks the version bump from
their gitmojis (see `internal/release`):

The bump follows the `semver` field of the official gitmoji list
(`internal/release/gitmojis.json`):

| Commits since the last release include | Bump |
|---|---|
| 💥, or a `BREAKING CHANGE:` line in the body | major |
| ✨ | minor |
| 🐛 🚑️ 🔒️ ⚡️ 🩹 🥅 ⏪️ ✏️ 🔧, dependency changes ⬆️ ⬇️ ➕ ➖ 📌, and others gitmoji marks as patch | patch |
| only 📝 ✅ 👷 💚 ♻️ 🔥 🚚 🎨 🚨 🔨 and other changes gitmoji marks as no-release | no release |

While the version is below 1.0.0, 💥 bumps the minor version. The first
release is v0.1.0. If a release is due, the workflow tags it and GoReleaser
publishes binaries for Linux, macOS and Windows (amd64 and arm64) with a
changelog grouped by gitmoji. A PR title without a gitmoji would never
trigger a release, so the Gitmoji workflow fails a pull request whose title,
or any of its commits, doesn't start with one (`go run ./tools/gitmojicheck -title
"..."` or `-commits BASE..HEAD` to check locally).

To pick the version yourself (e.g. to go to v1.0.0), run the Release workflow
by hand with a version. To preview locally:

```bash
go run ./tools/nextversion
```
