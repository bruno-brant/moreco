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

See [gitmoji.dev](https://gitmoji.dev) for the full list. Pull request
titles follow the same format, since they become the commit message when a
PR is squash-merged.
