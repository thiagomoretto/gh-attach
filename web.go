// Browser-based upload for private repos.
//
// Raw URLs from a private assets repo never render inline in comments:
// GitHub's camo proxy fetches images anonymously. The only URLs that render
// for private content are the "user-attachments" ones the web UI creates on
// drag-and-drop — and there is no API for those. So this mode drives a real
// Chrome session (chromedp) against the comment box of the target issue/PR:
// it sets the file on the comment form's file input, waits for GitHub to
// insert the attachment markdown into the textarea, grabs it, and clears the
// box. Nothing is submitted through the browser.
//
// Login state lives in a dedicated Chrome profile under the user's config
// dir; populate it once with "gh-attach login".
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

func profileDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "gh-attach", "browser")
	return dir, os.MkdirAll(dir, 0o700)
}

// browserCtx returns a chromedp context. With cdp set (e.g.
// http://localhost:9222) it attaches to an already-running Chrome as a new
// tab instead of launching one — note that Chrome 136+ only allows remote
// debugging when started with a non-default --user-data-dir, so this cannot
// reach your everyday profile's cookies either; that restriction is Chrome's,
// not ours.
func browserCtx(headless bool, cdp string) (context.Context, context.CancelFunc, error) {
	if cdp != "" {
		allocCtx, cancelAlloc := chromedp.NewRemoteAllocator(context.Background(), cdp)
		ctx, cancelCtx := chromedp.NewContext(allocCtx)
		return ctx, func() { cancelCtx(); cancelAlloc() }, nil
	}
	dir, err := profileDir()
	if err != nil {
		return nil, nil, err
	}
	opts := []chromedp.ExecAllocatorOption{
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.UserDataDir(dir),
	}
	if headless {
		opts = append(opts, chromedp.Headless)
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancelCtx := chromedp.NewContext(allocCtx)
	cancel := func() {
		cancelCtx()
		cancelAlloc()
	}
	return ctx, cancel, nil
}

// runLogin opens a visible browser window on the GitHub login page and waits
// until a signed-in page is observed, persisting the session in the profile.
func runLogin() error {
	if cdp := os.Getenv("GH_ATTACH_CDP"); cdp != "" {
		return fmt.Errorf("GH_ATTACH_CDP is set — you're attaching to your own Chrome, sign in there instead")
	}
	ctx, cancel, err := browserCtx(false, "")
	if err != nil {
		return err
	}
	defer cancel()
	ctx, cancelTimeout := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelTimeout()

	fmt.Fprintln(os.Stderr, "A browser window opened — sign in to GitHub there. Waiting (5 min max)...")
	if err := chromedp.Run(ctx, chromedp.Navigate("https://github.com/login")); err != nil {
		return fmt.Errorf("could not open the login page: %w", err)
	}
	login, err := pollString(ctx, loginJS, 2*time.Second)
	if err != nil {
		return fmt.Errorf("no login detected within 5 minutes: %w", err)
	}
	fmt.Fprintf(os.Stderr, "Signed in as %s. Session saved; uploads run headless from now on.\n", login)
	return nil
}

const loginJS = `document.querySelector('meta[name="user-login"]')?.getAttribute('content') || ''`

// pollString evaluates js every interval until it yields a non-empty string.
// Unlike chromedp.Poll, it survives page navigations: Poll binds a function
// to the page's JS context and dies with "Inspected target navigated or
// closed (-32000)" on any redirect — which GitHub's login flow does several
// times. Transient evaluation errors are therefore ignored; the context's
// deadline is the timeout.
func pollString(ctx context.Context, js string, interval time.Duration) (string, error) {
	for {
		var out string
		if err := chromedp.Run(ctx, chromedp.Evaluate(js, &out)); err == nil && out != "" {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
		}
	}
}

// pollBool is pollString for predicates: loops until js evaluates to true.
func pollBool(ctx context.Context, js string, interval time.Duration) error {
	for {
		var out bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(js, &out)); err == nil && out {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// targetPattern also used by web mode: owner/repo#123.
func targetURL(target string) (string, error) {
	if strings.HasPrefix(target, "https://") {
		return target, nil
	}
	m := commentTarget.FindStringSubmatch(target)
	if m == nil {
		return "", fmt.Errorf("invalid target %q: expected owner/repo#123 or an https:// URL", target)
	}
	// /issues/N works for pull requests too (GitHub redirects).
	return fmt.Sprintf("https://github.com/%s/issues/%s", m[1], m[2]), nil
}

// pickFileInputJS tags the comment form's file input with data-gh-attach so
// later steps can address it unambiguously. Selector fallbacks cover the
// classic Rails comment form and newer markup; last match wins because the
// new-comment box sits at the bottom of the page (edit forms come earlier).
const pickFileInputJS = `(() => {
	const pick = (sel) => { const all = document.querySelectorAll(sel); return all[all.length - 1]; };
	const input = pick('.js-new-comment-form input[type=file]')
		|| pick('file-attachment input[type=file]')
		|| pick('input[type=file]');
	if (!input) return false;
	input.setAttribute('data-gh-attach', '1');
	return true;
})()`

// attachmentsReadyJS returns true once the tagged input's textarea holds n
// finished attachment links and no in-flight "Uploading" placeholder.
func attachmentsReadyJS(n int) string {
	return fmt.Sprintf(`(() => {
		const re = /!\[[^\]]*\]\(https:\/\/[^)\s]*(user-attachments|user-images)[^)\s]*\)/g;
		for (const ta of document.querySelectorAll('textarea')) {
			if (/Uploading/.test(ta.value)) return false;
			const m = ta.value.match(re);
			if (m && m.length >= %d) return true;
		}
		return false;
	})()`, n)
}

// harvestJS pulls the attachment markdown out of the textarea and clears it,
// leaving the page as it was found.
const harvestJS = `(() => {
	for (const ta of document.querySelectorAll('textarea')) {
		if (/user-attachments|user-images/.test(ta.value)) {
			const v = ta.value;
			ta.value = '';
			ta.dispatchEvent(new Event('input', { bubbles: true }));
			return v;
		}
	}
	return '';
})()`

var attachmentMarkdown = regexp.MustCompile(`!\[[^\]]*\]\(https://[^)\s]*(?:user-attachments|user-images)[^)\s]*\)`)

// webUpload uploads files through the comment box of the target issue/PR and
// returns one markdown image snippet per file.
func webUpload(cfg config, files []string, target string) ([]string, error) {
	pageURL, err := targetURL(target)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if _, err := os.Stat(f); err != nil {
			return nil, err
		}
	}

	ctx, cancel, err := browserCtx(!cfg.headed, cfg.cdp)
	if err != nil {
		return nil, err
	}
	defer cancel()
	ctx, cancelTimeout := context.WithTimeout(ctx, time.Duration(60+60*len(files))*time.Second)
	defer cancelTimeout()

	if err := chromedp.Run(ctx, chromedp.Navigate(pageURL)); err != nil {
		return nil, fmt.Errorf("opening %s: %w", pageURL, err)
	}
	loginCtx, cancelLogin := context.WithTimeout(ctx, 15*time.Second)
	login, err := pollString(loginCtx, loginJS, 500*time.Millisecond)
	cancelLogin()
	if err != nil || login == "" {
		return nil, fmt.Errorf("browser session is not signed in to GitHub — run 'gh-attach login' first")
	}

	pickCtx, cancelPick := context.WithTimeout(ctx, 20*time.Second)
	err = pollBool(pickCtx, pickFileInputJS, 500*time.Millisecond)
	cancelPick()
	if err != nil {
		return nil, fmt.Errorf("no comment box with file upload found on %s (are you allowed to comment there?): %w", pageURL, err)
	}

	for i, file := range files {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		if err := chromedp.Run(ctx, chromedp.SetUploadFiles(`input[data-gh-attach="1"]`, []string{abs})); err != nil {
			return nil, fmt.Errorf("setting %s on the comment box file input: %w", file, err)
		}
		readyCtx, cancelReady := context.WithTimeout(ctx, 60*time.Second)
		err = pollBool(readyCtx, attachmentsReadyJS(i+1), time.Second)
		cancelReady()
		if err != nil {
			return nil, fmt.Errorf("upload of %s did not finish (GitHub may have rejected the file type/size): %w", file, err)
		}
	}

	var raw string
	if err := chromedp.Run(ctx, chromedp.Evaluate(harvestJS, &raw)); err != nil {
		return nil, err
	}
	snippets := attachmentMarkdown.FindAllString(raw, -1)
	if len(snippets) < len(files) {
		return nil, fmt.Errorf("expected %d attachment links, found %d in comment box", len(files), len(snippets))
	}
	return snippets, nil
}
