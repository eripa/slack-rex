# Contributing to `slack-rex`

Thanks for your interest in contributing to `slack-rex`! We welcome bug reports, feature PRs, terminal compatibility fixes, and documentation improvements.

## Branching Model

- **`main`** — Stable release branch. Protected; every merge to `main` automatically bumps the semver tag from conventional commits (`feat:` minor, `fix:` patch, `!:` major) and publishes a GitHub Release with macOS/Linux binaries and `checksums.txt`.
- **`develop`** — Default integration branch for all new features and fixes. **Please target `develop` for all pull requests.**
- **`feat/*` / `fix/*` / `docs/*`** — Short-lived topic branches branched off `develop`.

```sh
git checkout develop
git pull origin develop
git checkout -b feat/my-improvement
```

## Local Development

`slack-rex` is pure Go with zero CGo dependencies (`modernc.org/sqlite`), so building and testing is fast on both macOS and Linux:

```sh
# Format, vet, and run the full test suite (no Slack credentials or network needed)
gofmt -w .
go vet ./...
go test -race -count=1 ./...

# Build local binary
go build -o ./slack-rex ./cmd/slack-rex
```

## Guidelines

1. **Keep tests offline & self-contained** — All tests must run without Slack credentials, live sockets, or external network access (use in-memory `http.RoundTripper` and `net.Pipe()`).
2. **Never commit secrets or real workspace data** — Do not include real `xoxc-`/`xoxd-` tokens, workspace IDs, private channel names, or real user messages in test fixtures or screenshots.
3. **Preserve terminal rendering invariants** — Any TUI layout change should keep `TestScrollAndComposerIntegrity` and `TestRenderIntegrityAcrossSizes` passing (no grapheme splitting across ANSI codes, exact frame height, intact borders, visible composer).
4. **Keep PRs focused** — Small, focused pull requests targeting `develop` with clear descriptions and unit tests are easiest to review and merge quickly.

## Pull Request Checklist

Before opening a PR against `develop`:
- [ ] Branched from `develop` and targeting `develop`
- [ ] `gofmt -l .` returns empty
- [ ] `go vet ./...` passes with zero warnings
- [ ] `go test -race -count=1 ./...` passes
- [ ] Added/updated unit tests for new behavior or bug fixes
