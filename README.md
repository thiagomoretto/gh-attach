# gh-attach

Attach images to GitHub comments from the CLI.

GitHub's API has no endpoint for the drag-and-drop attachments the web UI creates (`user-attachments` URLs require a browser session). `gh-attach` gives you the scriptable equivalent: it commits the image to a GitHub repo of your choice via the contents API and prints a markdown snippet that renders in any GitHub comment — or posts the comment for you.

Single static binary, Go stdlib only, auth from `gh` or a token env var.

## Install

```bash
go install github.com/thiagomoretto/gh-attach@latest
```

Or build from source:

```bash
git clone https://github.com/thiagomoretto/gh-attach && cd gh-attach && go build
```

## Setup

1. Create a repo to hold the images, e.g. `youruser/assets`. **Make it public** — raw URLs from private repos won't render for other people.
2. Point `gh-attach` at it:

```bash
export GH_ATTACH_REPO=youruser/assets
```

Auth is resolved from `GH_TOKEN`, `GITHUB_TOKEN`, or `gh auth token` (in that order). The token needs `contents: write` on the assets repo, plus `issues: write` on the target repo if you use `-comment`.

## Usage

```bash
# Upload, print markdown to paste anywhere on GitHub
gh-attach shot.png
# → ![shot.png](https://raw.githubusercontent.com/youruser/assets/main/assets/2026/07/1753702000000-shot.png)

# Take an interactive screenshot (macOS), upload it, print markdown
gh-attach -capture

# Post a PR/issue comment with the image directly
gh-attach -comment owner/repo#123 -m "before/after the fix" shot.png

# Compose with the gh CLI
gh-attach shot1.png shot2.png | gh pr comment 123 --body-file -

# Just the URL
gh-attach -url shot.png
```

## Flags

| Flag | Env | Default | Description |
|------|-----|---------|-------------|
| `-repo` | `GH_ATTACH_REPO` | — | Assets repo as `owner/name` (required) |
| `-branch` | `GH_ATTACH_BRANCH` | `main` | Branch to commit to |
| `-dir` | `GH_ATTACH_DIR` | `assets` | Path prefix inside the repo |
| `-comment` | — | — | Post a comment to `owner/repo#123` (issue or PR) |
| `-m` | — | — | Comment body text (with `-comment`) |
| `-capture` | — | off | Interactive screenshot via `screencapture` (macOS) |
| `-url` | — | off | Print bare URLs instead of markdown |

Files are stored as `<dir>/<YYYY>/<MM>/<unix-millis>-<name>` so nothing ever collides and the repo stays browsable by month.

## Notes & limits

- Max file size is 25MB (GitHub contents API limit).
- Works for any file type GitHub can serve raw, but markdown `![]()` only renders images.
- If you need true `user-attachments` URLs (e.g. org policy blocks extra repos), the only route is browser automation (Playwright) against the comment box — deliberately out of scope here; a public assets repo is simpler and more durable.

## Development

```bash
go test ./...
go vet ./...
```

## License

MIT
