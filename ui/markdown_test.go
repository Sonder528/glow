package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExtractLinks(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		expected []link
	}{
		{
			name:     "empty body",
			body:     "",
			expected: nil,
		},
		{
			name:     "no links",
			body:     "This is a plain text without any links.",
			expected: []link{},
		},
		{
			name: "single link",
			body: "See [my document](./doc.md) for more info.",
			expected: []link{
				{Text: "my document", URL: "./doc.md"},
			},
		},
		{
			name: "multiple links",
			body: "See [doc1](./doc1.md) and [doc2](../other/doc2.md) for more info. Also check [external](https://example.com).",
			expected: []link{
				{Text: "doc1", URL: "./doc1.md"},
				{Text: "doc2", URL: "../other/doc2.md"},
				{Text: "external", URL: "https://example.com"},
			},
		},
		{
			name: "link with special characters",
			body: "See [my file](./my%20file.md) for more info.",
			expected: []link{
				{Text: "my file", URL: "./my%20file.md"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &markdown{Body: tt.body}
			md.ExtractLinks()

			if len(md.links) != len(tt.expected) {
				t.Errorf("expected %d links, got %d", len(tt.expected), len(md.links))
				return
			}

			for i, expected := range tt.expected {
				if md.links[i].Text != expected.Text {
					t.Errorf("link %d text: expected %q, got %q", i, expected.Text, md.links[i].Text)
				}
				if md.links[i].URL != expected.URL {
					t.Errorf("link %d URL: expected %q, got %q", i, expected.URL, md.links[i].URL)
				}
			}
		})
	}
}

func TestGetRelativeLinks(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		expected []link
	}{
		{
			name:     "no links",
			body:     "Plain text",
			expected: []link{},
		},
		{
			name: "only absolute URLs",
			body: "Check [GitHub](https://github.com) and [GitLab](https://gitlab.com)",
			expected: []link{},
		},
		{
			name: "mixed links",
			body: "See [local](./local.md), [parent](../parent.md), and [external](https://example.com)",
			expected: []link{
				{Text: "local", URL: "./local.md"},
				{Text: "parent", URL: "../parent.md"},
			},
		},
		{
			name: "only relative links",
			body: "[link1](./a.md) and [link2](./b.md)",
			expected: []link{
				{Text: "link1", URL: "./a.md"},
				{Text: "link2", URL: "./b.md"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &markdown{Body: tt.body}
			links := md.GetRelativeLinks()

			if len(links) != len(tt.expected) {
				t.Errorf("expected %d relative links, got %d", len(tt.expected), len(links))
				return
			}

			for i, expected := range tt.expected {
				if links[i].Text != expected.Text {
					t.Errorf("link %d text: expected %q, got %q", i, expected.Text, links[i].Text)
				}
				if links[i].URL != expected.URL {
					t.Errorf("link %d URL: expected %q, got %q", i, expected.URL, links[i].URL)
				}
			}
		})
	}
}

func TestIsAbsoluteURL(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		expected bool
	}{
		{"empty string", "", false},
		{"http URL", "http://example.com", true},
		{"https URL", "https://example.com/path", true},
		{"github protocol", "github://user/repo", true},
		{"relative path", "./doc.md", false},
		{"relative path without dot", "doc.md", false},
		{"parent path", "../doc.md", false},
		{"absolute Unix path", "/home/user/doc.md", true},
		{"absolute Windows path", "C:\\Users\\user\\doc.md", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isAbsoluteURL(tt.url)
			if result != tt.expected {
				t.Errorf("isAbsoluteURL(%q): expected %v, got %v", tt.url, tt.expected, result)
			}
		})
	}
}

func TestResolveLink(t *testing.T) {
	tmpDir := t.TempDir()

	currentDoc := filepath.Join(tmpDir, "current.md")
	existingDoc := filepath.Join(tmpDir, "existing.md")
	subDir := filepath.Join(tmpDir, "subdir")
	subDoc := filepath.Join(subDir, "sub.md")
	parentDoc := filepath.Join(filepath.Dir(tmpDir), "parent.md")

	os.WriteFile(existingDoc, []byte("existing"), 0644)
	os.Mkdir(subDir, 0755)
	os.WriteFile(subDoc, []byte("sub"), 0644)
	os.WriteFile(parentDoc, []byte("parent"), 0644)

	tests := []struct {
		name           string
		localPath      string
		linkURL        string
		expectedExists bool
		expectError    bool
	}{
		{
			name:           "existing file in same directory",
			localPath:      currentDoc,
			linkURL:        "./existing.md",
			expectedExists: true,
			expectError:    false,
		},
		{
			name:           "existing file in subdirectory",
			localPath:      currentDoc,
			linkURL:        "./subdir/sub.md",
			expectedExists: true,
			expectError:    false,
		},
		{
			name:           "non-existing file",
			localPath:      currentDoc,
			linkURL:        "./nonexistent.md",
			expectedExists: false,
			expectError:    false,
		},
		{
			name:           "existing file in parent directory",
			localPath:      subDoc,
			linkURL:        "../existing.md",
			expectedExists: true,
			expectError:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := &markdown{localPath: tt.localPath}
			resolvedPath, exists, err := md.ResolveLink(tt.linkURL)

			if tt.expectError && err == nil {
				t.Error("expected error but got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if exists != tt.expectedExists {
				t.Errorf("exists: expected %v, got %v (resolved to %s)", tt.expectedExists, exists, resolvedPath)
			}
		})
	}
}

func TestResolveLinkWithoutLocalPath(t *testing.T) {
	md := &markdown{localPath: ""}
	_, _, err := md.ResolveLink("./doc.md")
	if err == nil {
		t.Error("expected error when localPath is empty")
	}
}

func TestFindReadmeInDir(t *testing.T) {
	tmpDir := t.TempDir()

	tests := []struct {
		name           string
		setup          func() string
		expectedResult string
	}{
		{
			name: "README.md exists",
			setup: func() string {
				readmePath := filepath.Join(tmpDir, "README.md")
				os.WriteFile(readmePath, []byte("# README"), 0644)
				return tmpDir
			},
			expectedResult: filepath.Join(tmpDir, "README.md"),
		},
		{
			name: "no readme file",
			setup: func() string {
				emptyDir := filepath.Join(tmpDir, "empty")
				os.Mkdir(emptyDir, 0755)
				return emptyDir
			},
			expectedResult: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.setup()
			result := findReadmeInDir(dir)
			if result != tt.expectedResult {
				t.Errorf("expected %q, got %q", tt.expectedResult, result)
			}
		})
	}
}
