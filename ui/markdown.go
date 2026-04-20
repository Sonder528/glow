package ui

import (
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode"

	"github.com/charmbracelet/log"
	"github.com/dustin/go-humanize"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var (
	markdownLinkRegex = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
)

type link struct {
	Text string
	URL  string
}

type markdown struct {
	// Full path of a local markdown file. Only relevant to local documents and
	// those that have been stashed in this session.
	localPath string

	// Value we filter against. This exists so that we can maintain positions
	// of filtered items if notes are edited while a filter is active. This
	// field is ephemeral, and should only be referenced during filtering.
	filterValue string

	Body    string
	Note    string
	Modtime time.Time

	// Parsed links from the markdown content
	links []link
}

// ExtractLinks parses and extracts all markdown links from the body.
func (m *markdown) ExtractLinks() {
	if m.Body == "" {
		m.links = nil
		return
	}

	matches := markdownLinkRegex.FindAllStringSubmatch(m.Body, -1)
	links := make([]link, 0, len(matches))

	for _, match := range matches {
		if len(match) >= 3 {
			links = append(links, link{
				Text: match[1],
				URL:  match[2],
			})
		}
	}

	m.links = links
}

// GetRelativeLinks returns only the links that are relative (not absolute URLs).
func (m *markdown) GetRelativeLinks() []link {
	if m.links == nil {
		m.ExtractLinks()
	}

	relativeLinks := []link{}
	for _, l := range m.links {
		if !isAbsoluteURL(l.URL) {
			relativeLinks = append(relativeLinks, l)
		}
	}
	return relativeLinks
}

// ResolveLink resolves a relative link to an absolute file path.
// Returns the absolute path and a boolean indicating if the file exists.
func (m *markdown) ResolveLink(linkURL string) (string, bool, error) {
	if m.localPath == "" {
		return "", false, fmt.Errorf("cannot resolve link: no local path available")
	}

	if isAbsoluteURL(linkURL) {
		return linkURL, false, nil
	}

	baseDir := filepath.Dir(m.localPath)
	resolvedPath := filepath.Join(baseDir, linkURL)

	resolvedPath, err := filepath.Abs(resolvedPath)
	if err != nil {
		return "", false, fmt.Errorf("failed to resolve path: %w", err)
	}

	info, err := os.Stat(resolvedPath)
	if err != nil {
		if os.IsNotExist(err) {
			return resolvedPath, false, nil
		}
		return "", false, fmt.Errorf("failed to check file existence: %w", err)
	}

	if info.IsDir() {
		resolvedPath = findReadmeInDir(resolvedPath)
		if resolvedPath == "" {
			return "", false, fmt.Errorf("directory has no README file")
		}
		_, err := os.Stat(resolvedPath)
		if err != nil {
			return "", false, err
		}
		return resolvedPath, true, nil
	}

	return resolvedPath, true, nil
}

func isAbsoluteURL(u string) bool {
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	return parsed.Scheme != "" || filepath.IsAbs(u)
}

func findReadmeInDir(dir string) string {
	readmeNames := []string{
		"README.md", "README", "Readme.md", "Readme", "readme.md", "readme",
	}
	for _, name := range readmeNames {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// Generate the value we're doing to filter against.
func (m *markdown) buildFilterValue() {
	note, err := normalize(m.Note)
	if err != nil {
		log.Error("error normalizing", "note", m.Note, "error", err)
		m.filterValue = m.Note
	}

	m.filterValue = note
}

func (m markdown) relativeTime() string {
	return relativeTime(m.Modtime)
}

// Normalize text to aid in the filtering process. In particular, we remove
// diacritics, "ö" becomes "o". Note that Mn is the unicode key for nonspacing
// marks.
func normalize(in string) (string, error) {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, in)
	if err != nil {
		return "", fmt.Errorf("error normalizing: %w", err)
	}
	return out, nil
}

// Return the time in a human-readable format relative to the current time.
func relativeTime(then time.Time) string {
	now := time.Now()
	if ago := now.Sub(then); ago < time.Minute {
		return "just now"
	} else if ago < humanize.Week {
		return humanize.CustomRelTime(then, now, "ago", "from now", magnitudes)
	}
	return then.Format("02 Jan 2006 15:04 MST")
}

// Magnitudes for relative time.
var magnitudes = []humanize.RelTimeMagnitude{
	{D: time.Second, Format: "now", DivBy: time.Second},
	{D: 2 * time.Second, Format: "1 second %s", DivBy: 1},
	{D: time.Minute, Format: "%d seconds %s", DivBy: time.Second},
	{D: 2 * time.Minute, Format: "1 minute %s", DivBy: 1},
	{D: time.Hour, Format: "%d minutes %s", DivBy: time.Minute},
	{D: 2 * time.Hour, Format: "1 hour %s", DivBy: 1},
	{D: humanize.Day, Format: "%d hours %s", DivBy: time.Hour},
	{D: 2 * humanize.Day, Format: "1 day %s", DivBy: 1},
	{D: humanize.Week, Format: "%d days %s", DivBy: humanize.Day},
	{D: 2 * humanize.Week, Format: "1 week %s", DivBy: 1},
	{D: humanize.Month, Format: "%d weeks %s", DivBy: humanize.Week},
	{D: 2 * humanize.Month, Format: "1 month %s", DivBy: 1},
	{D: humanize.Year, Format: "%d months %s", DivBy: humanize.Month},
	{D: 18 * humanize.Month, Format: "1 year %s", DivBy: 1},
	{D: 2 * humanize.Year, Format: "2 years %s", DivBy: 1},
	{D: humanize.LongTime, Format: "%d years %s", DivBy: humanize.Year},
	{D: math.MaxInt64, Format: "a long while %s", DivBy: 1},
}
