# gh-attach

[![CI](https://github.com/thiagomoretto/gh-attach/actions/workflows/ci.yml/badge.svg)](https://github.com/thiagomoretto/gh-attach/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Attach images to GitHub comments from the CLI.

GitHub's API has no endpoint for the drag-and-drop attachments the web UI creates (`user-attachments` URLs require a browser session). `gh-attach` gives you two scriptable equivalents:

1. **Assets-repo mode (default):** commits the image to a GitHub repo of your choice via the contents API and prints a markdown snippet. Simple and fast, but the assets repo must be **public** for the images to render.
2. **Web mode (`-web`):** drives a real Chrome session (headless, via [chromedp](https://github.com/chromedp/chromedp)) against the comment box of the target issue/PR to create a genuine GitHub attachment (`user-attachments` URL). These render inline **in private repos** and inherit the repo's permissions — the right choice when your screenshots can't live in a public repo.

Either way it prints markdown to paste — or posts the comment for you. Single static binary, auth from `gh` or a token env var.

## Install

With Go:

```bash
go install github.com/thiagomoretto/gh-attach@latest
```

Or grab a prebuilt binary for macOS, Linux, or Windows from the [releases page](https://github.com/thiagomoretto/gh-attach/releases) and drop it on your `PATH`.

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

### Private repos (`-web`)

```bash
# One-time: a browser window opens, sign in to GitHub, done.
# The session persists in a dedicated Chrome profile (~/.config/gh-attach/browser).
gh-attach login

# Upload as a real GitHub attachment using the comment box of the target PR/issue
# (nothing is submitted through the browser — it only borrows the uploader)
gh-attach -web -target owner/repo#123 shot.png
# → <img alt="shot" src="https://github.com/user-attachments/assets/…" />
#   (GitHub's own snippet — images come back as an <img> tag, other files as markdown)

# Screenshot → attachment → comment posted on the PR, all in one go
gh-attach -web -capture -comment owner/repo#123 -m "before/after the fix"

# Watch the browser while it works (debugging)
gh-attach -web -headed -target owner/repo#123 shot.png
```

Web mode needs Chrome/Chromium installed and requires you to have access to the target issue/PR (that's also what scopes who can see the attachment). If GitHub changes its comment-box markup, run with `-headed` to see what's going on.

**Why doesn't it use my normal Chrome window/cookies?** It can't: Chrome locks the profile directory while running (a second process can't open it), and Chrome 136+ refuses remote debugging on the default profile precisely so tools like this can't read your everyday cookies. Hence the dedicated profile + one-time `gh-attach login` — after that, uploads run headless with no window at all. If you really want to reuse a running Chrome, start one with debugging enabled on a separate data dir and point `-cdp` (or `GH_ATTACH_CDP`) at it:

```bash
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  --remote-debugging-port=9222 --user-data-dir="$HOME/.gh-attach-chrome" &
gh-attach -web -cdp http://localhost:9222 -target owner/repo#123 shot.png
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
| `-web` | — | off | Upload via browser as a real GitHub attachment (private repos) |
| `-target` | — | — | Issue/PR whose comment box to use in `-web` mode (defaults to `-comment`) |
| `-headed` | — | off | Show the browser window in `-web` mode |
| `-cdp` | `GH_ATTACH_CDP` | — | Attach to a running Chrome (`http://localhost:9222`) instead of launching one |

Files are stored as `<dir>/<YYYY>/<MM>/<unix-millis>-<name>` so nothing ever collides and the repo stays browsable by month.

## Notes & limits

- Assets-repo mode: max file size 25MB (GitHub contents API limit); repo must be public to render inline.
- Web mode: subject to GitHub's own attachment limits (10MB images on free plans); needs Chrome and a one-time `gh-attach login`.
- Works for any file type GitHub accepts, but markdown `![]()` only renders images.

## Development

```bash
go test ./...
go vet ./...
```

CI runs tests on macOS and Linux for every push and PR. Tagging `v*` builds release binaries for macOS (arm64/amd64), Linux (amd64/arm64), and Windows (amd64) and attaches them to a GitHub release.

## Releasing

```bash
git tag v0.1.0 && git push origin v0.1.0
```

## License

[MIT](LICENSE) — contributions welcome.
