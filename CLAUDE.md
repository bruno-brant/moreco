# moreco

Go CLI that keeps per-repo editor config in a private git "store" repo and
restores it into clones and worktrees. Design: `docs/design.md`.

## Commands

- Test: `go test ./...` (needs git; tests create repos in temp dirs)
- Lint: `gofmt -l .` must print nothing; `go vet ./...`

## Commit messages

Use gitmoji, as described in `CONTRIBUTING.md`: `<emoji> <imperative summary>`,
with the emoji character (e.g. `✨ Add moreco diff`), not the `:shortcode:`.
Pick the emoji for the commit's single intention (✨ feature, 🐛 fix,
♻️ refactor, ✅ tests, 📝 docs, 👷 CI, 🔥 removal, ...). PRs are squash-merged
with the PR title as the commit subject, so the PR title must use the same
format and carry the gitmoji for the whole change.

## Releases

Automatic on push to `main` (`.github/workflows/release.yml`): the version
bump comes from the gitmojis since the last tag (`internal/release`,
`go run ./tools/nextversion` to preview). So the gitmoji matters: ✨ releases
a minor, 🐛 a patch, 💥 a major (minor before 1.0), 📝/✅/👷/♻️ nothing (the
official gitmoji `semver` field, in `internal/release/gitmojis.json`). CI
fails PRs whose title or commits lack a gitmoji (`tools/gitmojicheck`).
