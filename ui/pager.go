package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glow/v2/utils"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/log"
	"github.com/fsnotify/fsnotify"
	runewidth "github.com/mattn/go-runewidth"
	"github.com/muesli/reflow/ansi"
	"github.com/muesli/reflow/truncate"
	"github.com/muesli/termenv"
)

const (
	statusBarHeight = 1
	lineNumberWidth = 4
)

var (
	pagerHelpHeight int

	mintGreen = lipgloss.AdaptiveColor{Light: "#89F0CB", Dark: "#89F0CB"}
	darkGreen = lipgloss.AdaptiveColor{Light: "#1C8760", Dark: "#1C8760"}

	lineNumberFg = lipgloss.AdaptiveColor{Light: "#656565", Dark: "#7D7D7D"}

	statusBarNoteFg = lipgloss.AdaptiveColor{Light: "#656565", Dark: "#7D7D7D"}
	statusBarBg     = lipgloss.AdaptiveColor{Light: "#E6E6E6", Dark: "#242424"}

	statusBarScrollPosStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#949494", Dark: "#5A5A5A"}).
				Background(statusBarBg).
				Render

	statusBarNoteStyle = lipgloss.NewStyle().
				Foreground(statusBarNoteFg).
				Background(statusBarBg).
				Render

	statusBarHelpStyle = lipgloss.NewStyle().
				Foreground(statusBarNoteFg).
				Background(lipgloss.AdaptiveColor{Light: "#DCDCDC", Dark: "#323232"}).
				Render

	statusBarMessageStyle = lipgloss.NewStyle().
				Foreground(mintGreen).
				Background(darkGreen).
				Render

	statusBarMessageScrollPosStyle = lipgloss.NewStyle().
					Foreground(mintGreen).
					Background(darkGreen).
					Render

	statusBarMessageHelpStyle = lipgloss.NewStyle().
					Foreground(lipgloss.Color("#B6FFE4")).
					Background(green).
					Render

	helpViewStyle = lipgloss.NewStyle().
			Foreground(statusBarNoteFg).
			Background(lipgloss.AdaptiveColor{Light: "#f2f2f2", Dark: "#1B1B1B"}).
			Render

	lineNumberStyle = lipgloss.NewStyle().
			Foreground(lineNumberFg).
			Render
)

type (
	contentRenderedMsg string
	reloadMsg          struct{}
)

type pagerState int

const (
	pagerStateBrowse pagerState = iota
	pagerStateStatusMessage
)

type historyEntry struct {
	markdown markdown
	scrollY  int
}

type pagerModel struct {
	common   *commonModel
	viewport viewport.Model
	state    pagerState
	showHelp bool

	statusMessage      string
	statusMessageTimer *time.Timer

	// Current document being rendered, sans-glamour rendering. We cache
	// it here so we can re-render it on resize.
	currentDocument markdown

	// Link navigation
	linkMode       bool
	selectedLink   int
	relativeLinks  []link

	// Navigation history
	historyBack    []historyEntry
	historyForward []historyEntry

	watcher *fsnotify.Watcher
}

func newPagerModel(common *commonModel) pagerModel {
	// Init viewport
	vp := viewport.New(0, 0)
	vp.YPosition = 0
	vp.HighPerformanceRendering = config.HighPerformancePager

	m := pagerModel{
		common:   common,
		state:    pagerStateBrowse,
		viewport: vp,
	}
	m.initWatcher()
	return m
}

func (m *pagerModel) setSize(w, h int) {
	m.viewport.Width = w
	m.viewport.Height = h - statusBarHeight

	if m.showHelp {
		if pagerHelpHeight == 0 {
			pagerHelpHeight = strings.Count(m.helpView(), "\n")
		}
		m.viewport.Height -= (statusBarHeight + pagerHelpHeight)
	}
}

func (m *pagerModel) setContent(s string) {
	m.viewport.SetContent(s)
}

func (m *pagerModel) toggleHelp() {
	m.showHelp = !m.showHelp
	m.setSize(m.common.width, m.common.height)
	if m.viewport.PastBottom() {
		m.viewport.GotoBottom()
	}
}

type pagerStatusMessage struct {
	message string
	isError bool
}

// Perform stuff that needs to happen after a successful markdown stash. Note
// that the returned command should be sent back the through the pager
// update function.
func (m *pagerModel) showStatusMessage(msg pagerStatusMessage) tea.Cmd {
	// Show a success message to the user
	m.state = pagerStateStatusMessage
	m.statusMessage = msg.message
	if m.statusMessageTimer != nil {
		m.statusMessageTimer.Stop()
	}
	m.statusMessageTimer = time.NewTimer(statusMessageTimeout)

	return waitForStatusMessageTimeout(pagerContext, m.statusMessageTimer)
}

func (m *pagerModel) unload() {
	log.Debug("unload")
	if m.showHelp {
		m.toggleHelp()
	}
	if m.statusMessageTimer != nil {
		m.statusMessageTimer.Stop()
	}
	m.state = pagerStateBrowse
	m.viewport.SetContent("")
	m.viewport.YOffset = 0
	m.unwatchFile()
}

func (m *pagerModel) refreshLinks() {
	if m.currentDocument.Body == "" {
		m.relativeLinks = nil
		return
	}
	m.relativeLinks = m.currentDocument.GetRelativeLinks()
}

func (m *pagerModel) enterLinkMode() {
	m.refreshLinks()
	if len(m.relativeLinks) == 0 {
		return
	}
	m.linkMode = true
	m.selectedLink = 0
}

func (m *pagerModel) exitLinkMode() {
	m.linkMode = false
	m.selectedLink = 0
}

func (m *pagerModel) nextLink() {
	if len(m.relativeLinks) == 0 {
		return
	}
	if !m.linkMode {
		m.enterLinkMode()
		return
	}
	m.selectedLink = (m.selectedLink + 1) % len(m.relativeLinks)
}

func (m *pagerModel) prevLink() {
	if len(m.relativeLinks) == 0 {
		return
	}
	if !m.linkMode {
		m.enterLinkMode()
		return
	}
	m.selectedLink = (m.selectedLink - 1 + len(m.relativeLinks)) % len(m.relativeLinks)
}

func (m *pagerModel) goBack() bool {
	if len(m.historyBack) == 0 {
		return false
	}
	entry := m.historyBack[len(m.historyBack)-1]
	m.historyBack = m.historyBack[:len(m.historyBack)-1]
	m.historyForward = append(m.historyForward, historyEntry{
		markdown: m.currentDocument,
		scrollY:  m.viewport.YOffset,
	})
	m.currentDocument = entry.markdown
	m.viewport.YOffset = entry.scrollY
	m.exitLinkMode()
	m.refreshLinks()
	return true
}

func (m *pagerModel) goForward() bool {
	if len(m.historyForward) == 0 {
		return false
	}
	entry := m.historyForward[len(m.historyForward)-1]
	m.historyForward = m.historyForward[:len(m.historyForward)-1]
	m.historyBack = append(m.historyBack, historyEntry{
		markdown: m.currentDocument,
		scrollY:  m.viewport.YOffset,
	})
	m.currentDocument = entry.markdown
	m.viewport.YOffset = entry.scrollY
	m.exitLinkMode()
	m.refreshLinks()
	return true
}

func (m *pagerModel) openCurrentLink() (bool, tea.Cmd) {
	if !m.linkMode || len(m.relativeLinks) == 0 {
		return false, nil
	}
	if m.selectedLink < 0 || m.selectedLink >= len(m.relativeLinks) {
		return false, nil
	}

	link := m.relativeLinks[m.selectedLink]
	resolvedPath, exists, err := m.currentDocument.ResolveLink(link.URL)

	if err != nil {
		log.Error("error resolving link", "url", link.URL, "error", err)
		return false, m.showStatusMessage(pagerStatusMessage{
			message: fmt.Sprintf("Error: %v", err),
			isError: true,
		})
	}

	if !exists {
		log.Warn("link target does not exist", "url", link.URL, "resolved", resolvedPath)
		return false, m.showStatusMessage(pagerStatusMessage{
			message: fmt.Sprintf("File not found: %s", link.URL),
			isError: true,
		})
	}

	if resolvedPath == "" {
		return false, nil
	}

	info, err := os.Stat(resolvedPath)
	if err != nil {
		return false, m.showStatusMessage(pagerStatusMessage{
			message: fmt.Sprintf("Error: %v", err),
			isError: true,
		})
	}

	if !utils.IsMarkdownFile(resolvedPath) && !info.IsDir() {
		return false, m.showStatusMessage(pagerStatusMessage{
			message: fmt.Sprintf("Not a markdown file: %s", link.URL),
			isError: true,
		})
	}

	cwd, _ := os.Getwd()
	note := stripAbsolutePath(resolvedPath, cwd)

	newMd := markdown{
		localPath: resolvedPath,
		Note:      note,
		Modtime:   info.ModTime(),
	}

	m.historyBack = append(m.historyBack, historyEntry{
		markdown: m.currentDocument,
		scrollY:  m.viewport.YOffset,
	})
	m.historyForward = nil
	m.exitLinkMode()

	return true, loadLocalMarkdown(&newMd)
}

func (m pagerModel) update(msg tea.Msg) (pagerModel, tea.Cmd) {
	var (
		cmd  tea.Cmd
		cmds []tea.Cmd
	)

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", keyEsc:
			if m.linkMode {
				m.exitLinkMode()
				return m, nil
			}
			if m.state != pagerStateBrowse {
				m.state = pagerStateBrowse
				return m, nil
			}
		case "home", "g":
			if m.linkMode {
				m.exitLinkMode()
			}
			m.viewport.GotoTop()
			if m.viewport.HighPerformanceRendering {
				cmds = append(cmds, viewport.Sync(m.viewport))
			}
		case "end", "G":
			if m.linkMode {
				m.exitLinkMode()
			}
			m.viewport.GotoBottom()
			if m.viewport.HighPerformanceRendering {
				cmds = append(cmds, viewport.Sync(m.viewport))
			}

		case "d":
			if m.linkMode {
				m.exitLinkMode()
			}
			m.viewport.HalfViewDown()
			if m.viewport.HighPerformanceRendering {
				cmds = append(cmds, viewport.Sync(m.viewport))
			}

		case "u":
			if m.linkMode {
				m.exitLinkMode()
			}
			m.viewport.HalfViewUp()
			if m.viewport.HighPerformanceRendering {
				cmds = append(cmds, viewport.Sync(m.viewport))
			}

		case "e":
			if m.linkMode {
				m.exitLinkMode()
			}
			lineno := int(math.RoundToEven(float64(m.viewport.TotalLineCount()) * m.viewport.ScrollPercent()))
			if m.viewport.AtTop() {
				lineno = 0
			}
			log.Info(
				"opening editor",
				"file", m.currentDocument.localPath,
				"line", fmt.Sprintf("%d/%d", lineno, m.viewport.TotalLineCount()),
			)
			return m, openEditor(m.currentDocument.localPath, lineno)

		case "c":
			if m.linkMode {
				m.exitLinkMode()
			}
			// Copy using OSC 52
			termenv.Copy(m.currentDocument.Body)
			// Copy using native system clipboard
			_ = clipboard.WriteAll(m.currentDocument.Body)
			cmds = append(cmds, m.showStatusMessage(pagerStatusMessage{"Copied contents", false}))

		case "r":
			if m.linkMode {
				m.exitLinkMode()
			}
			return m, loadLocalMarkdown(&m.currentDocument)

		case "?":
			if m.linkMode {
				m.exitLinkMode()
			}
			m.toggleHelp()
			if m.viewport.HighPerformanceRendering {
				cmds = append(cmds, viewport.Sync(m.viewport))
			}

		case "tab":
			m.nextLink()
			if m.linkMode {
				link := m.relativeLinks[m.selectedLink]
				cmds = append(cmds, m.showStatusMessage(pagerStatusMessage{
					message: fmt.Sprintf("[%d/%d] %s -> %s", m.selectedLink+1, len(m.relativeLinks), link.Text, link.URL),
					isError: false,
				}))
			}

		case "shift+tab":
			m.prevLink()
			if m.linkMode {
				link := m.relativeLinks[m.selectedLink]
				cmds = append(cmds, m.showStatusMessage(pagerStatusMessage{
					message: fmt.Sprintf("[%d/%d] %s -> %s", m.selectedLink+1, len(m.relativeLinks), link.Text, link.URL),
					isError: false,
				}))
			}

		case keyEnter:
			if m.linkMode {
				opened, openCmd := m.openCurrentLink()
				if opened {
					return m, openCmd
				}
				if openCmd != nil {
					cmds = append(cmds, openCmd)
				}
			}

		case "backspace", "h":
			if m.linkMode {
				m.exitLinkMode()
				return m, nil
			}
			if m.goBack() {
				body := string(utils.RemoveFrontmatter([]byte(m.currentDocument.Body)))
				return m, renderWithGlamour(m, body)
			}
			return m, func() tea.Msg { return navigateBackMsg{} }

		case "l":
			if m.linkMode {
				m.exitLinkMode()
				return m, nil
			}
			if m.goForward() {
				body := string(utils.RemoveFrontmatter([]byte(m.currentDocument.Body)))
				return m, renderWithGlamour(m, body)
			}
		}

	// Glow has rendered the content
	case contentRenderedMsg:
		log.Info("content rendered", "state", m.state)

		m.setContent(string(msg))
		m.refreshLinks()
		if m.viewport.HighPerformanceRendering {
			cmds = append(cmds, viewport.Sync(m.viewport))
		}
		cmds = append(cmds, m.watchFile)

	// The file was changed on disk and we're reloading it
	case reloadMsg:
		return m, loadLocalMarkdown(&m.currentDocument)

	// We've finished editing the document, potentially making changes. Let's
	// retrieve the latest version of the document so that we display
	// up-to-date contents.
	case editorFinishedMsg:
		return m, loadLocalMarkdown(&m.currentDocument)

	// We've received terminal dimensions, either for the first time or
	// after a resize
	case tea.WindowSizeMsg:
		return m, renderWithGlamour(m, m.currentDocument.Body)

	case statusMessageTimeoutMsg:
		m.state = pagerStateBrowse
	}

	m.viewport, cmd = m.viewport.Update(msg)
	cmds = append(cmds, cmd)

	return m, tea.Batch(cmds...)
}

func (m pagerModel) View() string {
	var b strings.Builder
	fmt.Fprint(&b, m.viewport.View()+"\n")

	// Footer
	m.statusBarView(&b)

	if m.showHelp {
		fmt.Fprint(&b, "\n"+m.helpView())
	}

	return b.String()
}

func (m pagerModel) statusBarView(b *strings.Builder) {
	const (
		minPercent               float64 = 0.0
		maxPercent               float64 = 1.0
		percentToStringMagnitude float64 = 100.0
	)

	showStatusMessage := m.state == pagerStateStatusMessage

	// Logo
	logo := glowLogoView()

	// Scroll percent
	percent := math.Max(minPercent, math.Min(maxPercent, m.viewport.ScrollPercent()))
	scrollPercent := fmt.Sprintf(" %3.f%% ", percent*percentToStringMagnitude)
	if showStatusMessage {
		scrollPercent = statusBarMessageScrollPosStyle(scrollPercent)
	} else {
		scrollPercent = statusBarScrollPosStyle(scrollPercent)
	}

	// "Help" note
	var helpNote string
	if showStatusMessage {
		helpNote = statusBarMessageHelpStyle(" ? Help ")
	} else {
		helpNote = statusBarHelpStyle(" ? Help ")
	}

	// Note
	var note string
	if showStatusMessage {
		note = m.statusMessage
	} else {
		note = m.currentDocument.Note
	}
	note = truncate.StringWithTail(" "+note+" ", uint(max(0, //nolint:gosec
		m.common.width-
			ansi.PrintableRuneWidth(logo)-
			ansi.PrintableRuneWidth(scrollPercent)-
			ansi.PrintableRuneWidth(helpNote),
	)), ellipsis)
	if showStatusMessage {
		note = statusBarMessageStyle(note)
	} else {
		note = statusBarNoteStyle(note)
	}

	// Empty space
	padding := max(0,
		m.common.width-
			ansi.PrintableRuneWidth(logo)-
			ansi.PrintableRuneWidth(note)-
			ansi.PrintableRuneWidth(scrollPercent)-
			ansi.PrintableRuneWidth(helpNote),
	)
	emptySpace := strings.Repeat(" ", padding)
	if showStatusMessage {
		emptySpace = statusBarMessageStyle(emptySpace)
	} else {
		emptySpace = statusBarNoteStyle(emptySpace)
	}

	fmt.Fprintf(b, "%s%s%s%s%s",
		logo,
		note,
		emptySpace,
		scrollPercent,
		helpNote,
	)
}

func (m pagerModel) helpView() (s string) {
	col1 := []string{
		"g/home  go to top",
		"G/end   go to bottom",
		"c       copy contents",
		"e       edit this document",
		"r       reload this document",
		"esc     back to files",
		"q       quit",
	}

	col2 := []string{
		"tab        next link",
		"shift+tab  prev link",
		"enter      open link",
		"h/bs       go back",
		"l          go forward",
	}

	s += "\n"
	s += "k/↑      up                  " + col1[0] + "\n"
	s += "j/↓      down                " + col1[1] + "\n"
	s += "b/pgup   page up             " + col1[2] + "\n"
	s += "f/pgdn   page down           " + col1[3] + "\n"
	s += "u        ½ page up           " + col1[4] + "\n"
	s += "d        ½ page down         " + col1[5] + "\n"
	s += "                         " + col1[6] + "\n"
	s += "                         \n"
	s += "   ** Link Navigation **\n"
	s += "                         " + col2[0] + "\n"
	s += "                         " + col2[1] + "\n"
	s += "                         " + col2[2] + "\n"
	s += "                         " + col2[3] + "\n"
	s += "                         " + col2[4]

	s = indent(s, 2)

	// Fill up empty cells with spaces for background coloring
	if m.common.width > 0 {
		lines := strings.Split(s, "\n")
		for i := 0; i < len(lines); i++ {
			l := runewidth.StringWidth(lines[i])
			n := max(m.common.width-l, 0)
			lines[i] += strings.Repeat(" ", n)
		}

		s = strings.Join(lines, "\n")
	}

	return helpViewStyle(s)
}

// COMMANDS

func renderWithGlamour(m pagerModel, md string) tea.Cmd {
	return func() tea.Msg {
		s, err := glamourRender(m, md)
		if err != nil {
			log.Error("error rendering with Glamour", "error", err)
			return errMsg{err}
		}
		return contentRenderedMsg(s)
	}
}

// This is where the magic happens.
func glamourRender(m pagerModel, markdown string) (string, error) {
	trunc := lipgloss.NewStyle().MaxWidth(m.viewport.Width - lineNumberWidth).Render

	if !config.GlamourEnabled {
		return markdown, nil
	}

	isCode := !utils.IsMarkdownFile(m.currentDocument.Note)
	width := max(0, min(int(m.common.cfg.GlamourMaxWidth), m.viewport.Width)) //nolint:gosec
	if isCode {
		width = 0
	}

	options := []glamour.TermRendererOption{
		utils.GlamourStyle(m.common.cfg.GlamourStyle, isCode),
		glamour.WithWordWrap(width),
	}

	if m.common.cfg.PreserveNewLines {
		options = append(options, glamour.WithPreservedNewLines())
	}
	r, err := glamour.NewTermRenderer(options...)
	if err != nil {
		return "", fmt.Errorf("error creating glamour renderer: %w", err)
	}

	if isCode {
		markdown = utils.WrapCodeBlock(markdown, filepath.Ext(m.currentDocument.Note))
	}

	out, err := r.Render(markdown)
	if err != nil {
		return "", fmt.Errorf("error rendering markdown: %w", err)
	}

	if isCode {
		out = strings.TrimSpace(out)
	}

	// trim lines
	lines := strings.Split(out, "\n")

	var content strings.Builder
	for i, s := range lines {
		if isCode || m.common.cfg.ShowLineNumbers {
			content.WriteString(lineNumberStyle(fmt.Sprintf("%"+fmt.Sprint(lineNumberWidth)+"d", i+1)))
			content.WriteString(trunc(s))
		} else {
			content.WriteString(s)
		}

		// don't add an artificial newline after the last split
		if i+1 < len(lines) {
			content.WriteRune('\n')
		}
	}

	return content.String(), nil
}

func (m *pagerModel) initWatcher() {
	var err error
	m.watcher, err = fsnotify.NewWatcher()
	if err != nil {
		log.Error("error creating fsnotify watcher", "error", err)
	}
}

func (m *pagerModel) watchFile() tea.Msg {
	dir := m.localDir()

	if err := m.watcher.Add(dir); err != nil {
		log.Error("error adding dir to fsnotify watcher", "error", err)
		return nil
	}

	log.Info("fsnotify watching dir", "dir", dir)

	for {
		select {
		case event, ok := <-m.watcher.Events:
			if !ok || event.Name != m.currentDocument.localPath {
				continue
			}

			if !event.Has(fsnotify.Write) && !event.Has(fsnotify.Create) {
				continue
			}

			log.Debug("fsnotify event", "file", event.Name, "event", event.Op)
			return reloadMsg{}
		case err, ok := <-m.watcher.Errors:
			if !ok {
				continue
			}
			log.Debug("fsnotify error", "dir", dir, "error", err)
		}
	}
}

func (m *pagerModel) unwatchFile() {
	dir := m.localDir()

	err := m.watcher.Remove(dir)
	if err == nil {
		log.Debug("fsnotify dir unwatched", "dir", dir)
	} else {
		log.Error("fsnotify fail to unwatch dir", "dir", dir, "error", err)
	}
}

func (m *pagerModel) localDir() string {
	return filepath.Dir(m.currentDocument.localPath)
}
