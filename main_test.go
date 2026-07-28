package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testClient(server *httptest.Server) *ghClient {
	return &ghClient{token: "test-token", http: &http.Client{Timeout: 5 * time.Second}}
}

func TestUpload(t *testing.T) {
	var gotPath string
	var gotBody map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("method = %s, want PUT", r.Method)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer test-token" {
			t.Errorf("auth header = %q", auth)
		}
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	old := apiRoot
	apiRoot = server.URL
	defer func() { apiRoot = old }()

	file := filepath.Join(t.TempDir(), "my shot (1).png")
	if err := os.WriteFile(file, []byte("png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config{assetsRepo: "alice/assets", branch: "main", dir: "assets"}
	url, err := upload(testClient(server), cfg, file)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(gotPath, "/repos/alice/assets/contents/assets/") {
		t.Errorf("request path = %q", gotPath)
	}
	if strings.Contains(gotPath, " ") || strings.Contains(gotPath, "(") {
		t.Errorf("unsafe chars survived sanitization: %q", gotPath)
	}
	if decoded, _ := base64.StdEncoding.DecodeString(gotBody["content"]); string(decoded) != "png-bytes" {
		t.Errorf("uploaded content = %q", decoded)
	}
	if gotBody["branch"] != "main" {
		t.Errorf("branch = %q", gotBody["branch"])
	}
	if !strings.HasPrefix(url, "https://raw.githubusercontent.com/alice/assets/main/assets/") {
		t.Errorf("raw url = %q", url)
	}
	if !strings.HasSuffix(url, ".png") {
		t.Errorf("raw url lost extension: %q", url)
	}
}

func TestUploadEmptyFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "empty.png")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := upload(&ghClient{token: "t", http: http.DefaultClient}, config{assetsRepo: "a/b", branch: "main", dir: "assets"}, file)
	if err == nil {
		t.Fatal("expected error for empty file")
	}
}

func TestUploadAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message":"Not Found"}`))
	}))
	defer server.Close()
	old := apiRoot
	apiRoot = server.URL
	defer func() { apiRoot = old }()

	file := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := upload(testClient(server), config{assetsRepo: "alice/missing", branch: "main", dir: "assets"}, file)
	if err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Errorf("err = %v, want GitHub message surfaced", err)
	}
}

func TestPostComment(t *testing.T) {
	var gotPath, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		var payload map[string]string
		json.NewDecoder(r.Body).Decode(&payload)
		gotBody = payload["body"]
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"html_url":"https://github.com/alice/app/pull/7#issuecomment-1"}`))
	}))
	defer server.Close()
	old := apiRoot
	apiRoot = server.URL
	defer func() { apiRoot = old }()

	url, err := postComment(testClient(server), "alice/app#7", "hello ![x](y)")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/repos/alice/app/issues/7/comments" {
		t.Errorf("request path = %q", gotPath)
	}
	if gotBody != "hello ![x](y)" {
		t.Errorf("body = %q", gotBody)
	}
	if url != "https://github.com/alice/app/pull/7#issuecomment-1" {
		t.Errorf("url = %q", url)
	}
}

func TestPostCommentInvalidTarget(t *testing.T) {
	for _, target := range []string{"alice#7", "alice/app", "alice/app#", "#7", "alice/app#x"} {
		if _, err := postComment(&ghClient{token: "t", http: http.DefaultClient}, target, "b"); err == nil {
			t.Errorf("target %q: expected error", target)
		}
	}
}

func TestTargetURL(t *testing.T) {
	cases := map[string]string{
		"alice/app#7":                   "https://github.com/alice/app/issues/7",
		"https://github.com/a/b/pull/9": "https://github.com/a/b/pull/9",
	}
	for in, want := range cases {
		got, err := targetURL(in)
		if err != nil || got != want {
			t.Errorf("targetURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := targetURL("nonsense"); err == nil {
		t.Error("expected error for bad target")
	}
}

func TestAttachmentMarkdownExtraction(t *testing.T) {
	raw := "some text\n![shot](https://github.com/user-attachments/assets/abc-123)\n![old](https://user-images.githubusercontent.com/1/x.png)\n![not-attachment](https://example.com/x.png)\n" +
		`<img width="1" height="1" alt="gh-attach-test" src="https://github.com/user-attachments/assets/0f7f1281-9d81" />` + "\n" +
		`<img src="https://example.com/y.png" />`
	got := attachmentMarkdown.FindAllString(raw, -1)
	if len(got) != 3 {
		t.Fatalf("found %d snippets, want 3: %v", len(got), got)
	}
	if url := attachmentURL(got[0]); url != "https://github.com/user-attachments/assets/abc-123" {
		t.Errorf("attachmentURL = %q", url)
	}
	if url := attachmentURL(got[2]); url != "https://github.com/user-attachments/assets/0f7f1281-9d81" {
		t.Errorf("attachmentURL from img tag = %q", url)
	}
}
