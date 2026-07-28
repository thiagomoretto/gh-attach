// gh-attach uploads images to a GitHub "assets" repository and prints a
// markdown snippet you can paste into any GitHub comment. It can also post
// the comment directly on an issue or pull request.
//
// GitHub's API has no endpoint for the drag-and-drop attachments the web UI
// creates (user-images/user-attachments URLs require a browser session), so
// the reliable scriptable path is committing the image to a repo and linking
// its raw URL. That is exactly what this tool automates.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var apiRoot = "https://api.github.com" // var so tests can point it at a stub server

type config struct {
	assetsRepo string // owner/name of the repo that stores the images
	branch     string
	dir        string
	comment    string // owner/repo#123 — post a comment there
	message    string // comment body text (images appended below)
	capture    bool   // take an interactive screenshot (macOS) and upload it
	urlOnly    bool   // print bare URLs instead of markdown
	web        bool   // upload through the browser (user-attachments, works for private repos)
	target     string // page whose comment box to use in web mode (owner/repo#123 or URL)
	headed     bool   // show the browser window in web mode (debugging)
	cdp        string // attach to a running Chrome over CDP instead of launching one
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "login" {
		if err := runLogin(); err != nil {
			fatal("%v", err)
		}
		return
	}

	cfg := config{}
	flag.StringVar(&cfg.assetsRepo, "repo", os.Getenv("GH_ATTACH_REPO"), "assets repo as owner/name (env GH_ATTACH_REPO)")
	flag.StringVar(&cfg.branch, "branch", envOr("GH_ATTACH_BRANCH", "main"), "branch of the assets repo (env GH_ATTACH_BRANCH)")
	flag.StringVar(&cfg.dir, "dir", envOr("GH_ATTACH_DIR", "assets"), "directory prefix inside the assets repo (env GH_ATTACH_DIR)")
	flag.StringVar(&cfg.comment, "comment", "", "post a comment with the images to an issue/PR, e.g. owner/repo#123")
	flag.StringVar(&cfg.message, "m", "", "comment body text (used with -comment)")
	flag.BoolVar(&cfg.capture, "capture", false, "capture an interactive screenshot (macOS) and upload it")
	flag.BoolVar(&cfg.urlOnly, "url", false, "print bare URLs instead of markdown image tags")
	flag.BoolVar(&cfg.web, "web", false, "upload via the browser as a real GitHub attachment (renders in private repos)")
	flag.StringVar(&cfg.target, "target", "", "issue/PR whose comment box to use in -web mode, e.g. owner/repo#123 (defaults to -comment)")
	flag.BoolVar(&cfg.headed, "headed", false, "show the browser window in -web mode (debugging)")
	flag.StringVar(&cfg.cdp, "cdp", os.Getenv("GH_ATTACH_CDP"), "attach to a running Chrome, e.g. http://localhost:9222 (env GH_ATTACH_CDP)")
	flag.Usage = usage
	flag.Parse()

	files := flag.Args()
	if cfg.capture {
		path, err := captureScreenshot()
		if err != nil {
			fatal("screenshot capture failed: %v", err)
		}
		defer os.Remove(path)
		files = append(files, path)
	}
	if len(files) == 0 {
		usage()
		os.Exit(2)
	}

	var lines []string
	if cfg.web {
		target := cfg.target
		if target == "" {
			target = cfg.comment
		}
		if target == "" {
			fatal("-web needs a page with a comment box: pass -target owner/repo#123 (or -comment)")
		}
		snippets, err := webUpload(cfg, files, target)
		if err != nil {
			fatal("%v", err)
		}
		for _, md := range snippets {
			if cfg.urlOnly {
				lines = append(lines, attachmentURL(md))
			} else {
				lines = append(lines, md)
			}
		}
	} else {
		if cfg.assetsRepo == "" {
			fatal("no assets repo configured: pass -repo owner/name, set GH_ATTACH_REPO, or use -web for private repos")
		}
		if !strings.Contains(cfg.assetsRepo, "/") {
			fatal("invalid -repo %q: expected owner/name", cfg.assetsRepo)
		}
		client, err := newClient()
		if err != nil {
			fatal("%v", err)
		}
		for _, file := range files {
			url, err := upload(client, cfg, file)
			if err != nil {
				fatal("upload of %s failed: %v", file, err)
			}
			if cfg.urlOnly {
				lines = append(lines, url)
			} else {
				lines = append(lines, fmt.Sprintf("![%s](%s)", filepath.Base(file), url))
			}
		}
	}

	if cfg.comment != "" {
		client, err := newClient()
		if err != nil {
			fatal("%v", err)
		}
		body := strings.TrimSpace(cfg.message + "\n\n" + strings.Join(lines, "\n"))
		commentURL, err := postComment(client, cfg.comment, body)
		if err != nil {
			fatal("posting comment failed: %v", err)
		}
		fmt.Println(commentURL)
		return
	}
	fmt.Println(strings.Join(lines, "\n"))
}

func newClient() (*ghClient, error) {
	token, err := githubToken()
	if err != nil {
		return nil, err
	}
	return &ghClient{token: token, http: &http.Client{Timeout: 60 * time.Second}}, nil
}

var mdURL = regexp.MustCompile(`\((https://[^)\s]+)\)|src="(https://[^"]+)"`)

// attachmentURL extracts the URL from a snippet in either form GitHub
// inserts: markdown ![alt](url) or an <img src="url"> tag.
func attachmentURL(md string) string {
	if m := mdURL.FindStringSubmatch(md); m != nil {
		if m[1] != "" {
			return m[1]
		}
		return m[2]
	}
	return md
}

func usage() {
	fmt.Fprintf(os.Stderr, `gh-attach — attach images to GitHub comments from the CLI

Usage:
  gh-attach [flags] <image>...
  gh-attach -capture [flags]

Examples:
  gh-attach shot.png                          # upload to assets repo, print markdown
  gh-attach -url shot.png                     # print the bare URL
  gh-attach -capture                          # screenshot (macOS), upload, print markdown
  gh-attach -comment owner/repo#123 -m "before/after" shot.png
  gh-attach shot.png | gh pr comment 123 --body-file -

Private repos (real GitHub attachments, via your browser session):
  gh-attach login                             # one-time: sign in, session is saved
  gh-attach -web -target owner/repo#123 shot.png
  gh-attach -web -capture -comment owner/repo#123 -m "before/after"

Setup (assets-repo mode):
  Create a repo to hold the images (public renders for everyone) and set:
    export GH_ATTACH_REPO=youruser/assets
  Auth comes from GH_TOKEN, GITHUB_TOKEN, or "gh auth token".

Flags:
`)
	flag.PrintDefaults()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gh-attach: "+format+"\n", args...)
	os.Exit(1)
}

// githubToken resolves a token from the environment or the gh CLI.
func githubToken() (string, error) {
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v := os.Getenv(key); v != "" {
			return v, nil
		}
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err == nil {
		if token := strings.TrimSpace(string(out)); token != "" {
			return token, nil
		}
	}
	return "", fmt.Errorf("no GitHub token: set GH_TOKEN/GITHUB_TOKEN or log in with 'gh auth login'")
}

type ghClient struct {
	token string
	http  *http.Client
}

func (c *ghClient) do(method, url string, body any) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}

var unsafeChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// upload commits the file to the assets repo and returns its raw URL.
func upload(c *ghClient, cfg config, file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("file is empty")
	}
	if len(data) > 25*1024*1024 {
		return "", fmt.Errorf("file is %dMB; the contents API caps out at 25MB", len(data)/1024/1024)
	}

	name := unsafeChars.ReplaceAllString(filepath.Base(file), "-")
	now := time.Now().UTC()
	path := fmt.Sprintf("%s/%s/%d-%s", strings.Trim(cfg.dir, "/"), now.Format("2006/01"), now.UnixMilli(), name)

	url := fmt.Sprintf("%s/repos/%s/contents/%s", apiRoot, cfg.assetsRepo, path)
	payload := map[string]string{
		"message": "gh-attach: " + name,
		"content": base64.StdEncoding.EncodeToString(data),
		"branch":  cfg.branch,
	}
	body, status, err := c.do(http.MethodPut, url, payload)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", apiError(status, body)
	}
	return fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s", cfg.assetsRepo, cfg.branch, path), nil
}

var commentTarget = regexp.MustCompile(`^([^/\s]+/[^#\s]+)#(\d+)$`)

// postComment posts body as a comment on "owner/repo#123" (issue or PR) and
// returns the comment's html_url.
func postComment(c *ghClient, target, body string) (string, error) {
	m := commentTarget.FindStringSubmatch(target)
	if m == nil {
		return "", fmt.Errorf("invalid -comment target %q: expected owner/repo#123", target)
	}
	url := fmt.Sprintf("%s/repos/%s/issues/%s/comments", apiRoot, m[1], m[2])
	data, status, err := c.do(http.MethodPost, url, map[string]string{"body": body})
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", apiError(status, data)
	}
	var resp struct {
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", err
	}
	return resp.HTMLURL, nil
}

func apiError(status int, body []byte) error {
	var ghErr struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &ghErr)
	if ghErr.Message != "" {
		return fmt.Errorf("GitHub API returned %d: %s", status, ghErr.Message)
	}
	return fmt.Errorf("GitHub API returned %d", status)
}

// captureScreenshot runs the macOS interactive screenshot tool and returns
// the path of the captured PNG.
func captureScreenshot() (string, error) {
	bin, err := exec.LookPath("screencapture")
	if err != nil {
		return "", fmt.Errorf("screencapture not found (interactive capture is macOS-only); pass an image file instead")
	}
	tmp, err := os.CreateTemp("", "gh-attach-*.png")
	if err != nil {
		return "", err
	}
	tmp.Close()
	cmd := exec.Command(bin, "-i", tmp.Name())
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		os.Remove(tmp.Name())
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "could not create image") {
			return "", fmt.Errorf("macOS denied the screen capture — give your terminal app Screen Recording permission (System Settings → Privacy & Security → Screen & System Audio Recording), then restart the terminal")
		}
		if msg != "" {
			return "", fmt.Errorf("%s: %w", msg, err)
		}
		return "", err
	}
	info, err := os.Stat(tmp.Name())
	if err != nil || info.Size() == 0 {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("capture cancelled")
	}
	return tmp.Name(), nil
}
