// Package ui is painel's screen: panels of tools, scripts, projects and links,
// and a prompt that finds and runs any of them.
package ui

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/hud"
	"github.com/thiagokimo/nix-painel/internal/jobs"
	"github.com/thiagokimo/nix-painel/internal/output"
)

type mode int

const (
	// modePrompt sends keys to the prompt; it's where painel starts.
	modePrompt mode = iota
	// modeNormal moves around the panels with vim keys.
	modeNormal
)

type panel struct {
	kind   Kind
	items  []int // indices into Model.items
	cursor int
}

type Model struct {
	cfg    config.Config
	styles styles

	// static are the items from the config and the project folders; items
	// are those and then the jobs.
	static []Item
	items  []Item
	panels []*panel // only the kinds that have items
	focus  int

	mode    mode
	input   textinput.Model
	matches []int // indices into items, best first
	sel     int   // index into matches

	// choosing is the project painel is asking how to open, if any; choice
	// is the opener picked in projects.open_with.
	choosing *Item
	choice   int

	// hud takes the readings for the gauge panel at the top; snap is the
	// last one, zero until the first comes in.
	hud  *hud.Collector
	snap hud.Snapshot

	width, height int
	now           time.Time
	status        string
	statusErr     bool
}

type (
	tickMsg     time.Time
	hudMsg      hud.Snapshot
	execDoneMsg struct {
		name string
		err  error
		// viewed is set when what ran was a kept output being shown.
		viewed bool
	}
	openedMsg struct {
		name string
		err  error
	}
)

func New(cfg config.Config) Model {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = "type a name or alias"
	m := Model{cfg: cfg, styles: newStyles(cfg.Theme), input: in, now: time.Now(), hud: hud.NewCollector(cfg.HUD)}
	m.input.PlaceholderStyle = m.styles.muted
	m.input.TextStyle = m.styles.bright
	m.input.Cursor.Style = m.styles.accent
	m.input.Focus()
	m.load()
	return m
}

// load builds the items and panels again, keeping each panel's cursor where
// it can. Projects are found afresh, so new folders and branches show up.
func (m *Model) load() {
	m.static = buildItems(m.cfg)
	m.layout()
}

// layout builds the panels from the items and the last reading's jobs.
func (m *Model) layout() {
	cursors := map[Kind]int{}
	for _, p := range m.panels {
		cursors[p.kind] = p.cursor
	}
	focused := Kind(-1)
	if m.focus < len(m.panels) {
		focused = m.panels[m.focus].kind
	}

	m.items = append(append([]Item{}, m.static...), jobItems(m.snap.Jobs)...)
	m.panels = nil
	// In the order they're drawn: the jobs, above the tools, come first.
	for _, k := range []Kind{Job, Tool, Script, Project, Link} {
		p := &panel{kind: k}
		for i, it := range m.items {
			if it.Kind == k {
				p.items = append(p.items, i)
			}
		}
		if len(p.items) == 0 {
			continue
		}
		p.cursor = min(cursors[k], len(p.items)-1)
		if k == focused {
			m.focus = len(m.panels)
		}
		m.panels = append(m.panels, p)
	}
	if m.focus >= len(m.panels) {
		m.focus = 0
	}
	// Jobs that just showed up take the focus, unless the panels are being
	// moved around already: esc then enter watches the first.
	if _, had := cursors[Job]; !had && m.mode == modePrompt && len(m.panels) > 0 && m.panels[0].kind == Job {
		m.focus = 0
	}
	m.refilter()
}

// syncJobs brings the job items up to the last reading: in place while the
// same jobs are there, so the prompt's matches stay put, and with a new
// layout when one comes or goes.
func (m *Model) syncJobs() {
	js := m.snap.Jobs
	have := m.items[len(m.static):]
	same := len(have) == len(js)
	for i := 0; same && i < len(js); i++ {
		same = have[i].Name == js[i].Name
	}
	if !same {
		m.layout()
		return
	}
	for i, j := range js {
		have[i].Job = j
	}
}

// focusedKind is the kind of item under the cursor in navigation, or -1.
func (m Model) focusedKind() Kind {
	if m.mode != modeNormal || m.focus >= len(m.panels) {
		return -1
	}
	return m.panels[m.focus].kind
}

func (m *Model) refilter() {
	m.matches = match(m.items, m.input.Value())
	m.sel = 0
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, tick(), m.readHUD(0))
}

// hudEvery is how often the HUD is read again.
const hudEvery = 2 * time.Second

// readHUD takes the next reading after a while. Only one is ever pending, as
// the next is asked for when this one arrives.
func (m Model) readHUD(after time.Duration) tea.Cmd {
	c := m.hud
	return func() tea.Msg {
		time.Sleep(after)
		return hudMsg(c.Collect(time.Now()))
	}
}

func tick() tea.Cmd {
	return tea.Every(time.Second*15, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tickMsg:
		m.now = time.Time(msg)
		return m, tick()

	case hudMsg:
		m.snap = hud.Snapshot(msg)
		m.now = m.snap.Time
		m.syncJobs()
		return m, m.readHUD(hudEvery)

	case execDoneMsg:
		m.load()
		m.hud.Refresh()
		if msg.viewed {
			if msg.err != nil {
				m.setStatus(fmt.Sprintf("couldn't show %s: %v", msg.name, msg.err), true)
			}
			return m, nil
		}
		if msg.err != nil {
			m.setStatus(fmt.Sprintf("%s: %v", msg.name, msg.err), true)
		} else {
			m.setStatus(msg.name+" exited", false)
		}
		return m, nil

	case openedMsg:
		if msg.err != nil {
			m.setStatus(fmt.Sprintf("couldn't open %s: %v", msg.name, msg.err), true)
		} else {
			m.setStatus("opened "+msg.name, false)
		}
		return m, nil

	case tea.KeyMsg:
		m.status = ""
		if msg.Type == tea.KeyCtrlC {
			return m, tea.Quit
		}
		if m.choosing != nil {
			return m.chooseKey(msg)
		}
		if msg.String() == "ctrl+o" {
			run, ok := output.Latest()
			if !ok {
				m.setStatus("no output kept yet: scripts with pause keep theirs", true)
				return m, nil
			}
			return m.showOutput(run)
		}
		if m.mode == modePrompt {
			return m.promptKey(msg)
		}
		return m.normalKey(msg)
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m Model) promptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.input.Value() != "" {
			m.input.Reset()
			m.refilter()
		} else {
			m.mode = modeNormal
			m.input.Blur()
		}
		return m, nil

	case "enter":
		q := m.input.Value()
		if q == "" {
			return m, nil
		}
		m.input.Reset()
		matches := m.matches
		sel := m.sel
		m.refilter()
		if len(matches) > 0 {
			return m.activate(m.items[matches[sel]])
		}
		if u, ok := asURL(q); ok {
			return m, m.open(u, u)
		}
		if m.cfg.Search != "" {
			return m, m.open("search "+q, m.cfg.Search+url.QueryEscape(q))
		}
		m.setStatus("nothing matches "+q, true)
		return m, nil

	case "up", "ctrl+p", "ctrl+k":
		if m.sel > 0 {
			m.sel--
		}
		return m, nil

	case "down", "ctrl+n", "ctrl+j":
		if m.sel < len(m.matches)-1 {
			m.sel++
		}
		return m, nil

	case "tab":
		if len(m.matches) > 0 {
			m.input.SetValue(m.items[m.matches[m.sel]].Name)
			m.input.CursorEnd()
			m.refilter()
		}
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refilter()
	return m, cmd
}

func (m Model) normalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if len(m.panels) == 0 {
		if msg.String() == "q" {
			return m, tea.Quit
		}
		return m, nil
	}
	p := m.panels[m.focus]
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "/", "i", ":":
		m.mode = modePrompt
		return m, m.input.Focus()
	case "j", "down":
		if p.cursor < len(p.items)-1 {
			p.cursor++
		}
	case "k", "up":
		if p.cursor > 0 {
			p.cursor--
		}
	case "g", "home":
		p.cursor = 0
	case "G", "end":
		p.cursor = len(p.items) - 1
	case "l", "right", "tab":
		m.focus = (m.focus + 1) % len(m.panels)
	case "h", "left", "shift+tab":
		m.focus = (m.focus + len(m.panels) - 1) % len(m.panels)
	case "enter":
		return m.activate(m.items[p.items[p.cursor]])
	case "y":
		if it := m.items[p.items[p.cursor]]; it.Kind == Project && len(m.cfg.Projects.Alt) > 0 {
			return m, m.run(it, m.cfg.Projects.Alt)
		}
	case "r":
		m.load()
		m.setStatus("projects reloaded", false)
	case "x":
		it := m.items[p.items[p.cursor]]
		if it.Kind != Job {
			return m, nil
		}
		if err := jobs.Remove(jobs.Dir(), it.Name); err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		var left []jobs.Job
		for _, j := range m.snap.Jobs {
			if j.Name != it.Name {
				left = append(left, j)
			}
		}
		m.snap.Jobs = left
		m.layout()
		m.setStatus("dismissed "+it.Name, false)
	case "o":
		it := m.items[p.items[p.cursor]]
		if it.Kind == Job {
			return m.showOutput(output.Run{Name: it.Name, Path: it.Job.Log})
		}
		if !it.Pause {
			m.setStatus(it.Name+" doesn't keep its output: only entries with pause do", true)
			return m, nil
		}
		path := output.Path(it.Name)
		info, err := os.Stat(path)
		if err != nil {
			m.setStatus("no output kept for "+it.Name+" yet", true)
			return m, nil
		}
		return m.showOutput(output.Run{Name: it.Name, Path: path, Time: info.ModTime()})
	}
	return m, nil
}

// The shell that shows a kept output on the terminal itself, so it scrolls
// and selects like any other: the screen and scrollback are cleared first,
// so only this output is there. $0 is the title, $1 the text file.
const showScript = `printf '\033[H\033[2J\033[3J\033[1m%s\033[0m\n\n' "$0"; cat "$1"
printf '\n\033[2mscroll up to read it all; press enter to go back\033[0m'; read -r _`

// showOutput hands the terminal to a kept output, as plain text: the
// configured pager, or the terminal itself. The text sits next to the
// recording, just as private.
func (m Model) showOutput(run output.Run) (tea.Model, tea.Cmd) {
	raw, err := os.ReadFile(run.Path)
	if err != nil {
		m.setStatus(fmt.Sprintf("couldn't read %s's output: %v", run.Name, err), true)
		return m, nil
	}
	title, text := output.Text(run.Name, raw)
	txt := strings.TrimSuffix(run.Path, ".log") + ".txt"
	if err := os.WriteFile(txt, []byte(text), 0o600); err != nil {
		m.setStatus(fmt.Sprintf("couldn't write %s: %v", txt, err), true)
		return m, nil
	}
	argv := []string{"sh", "-c", showScript, title, txt}
	if len(m.cfg.Pager) > 0 {
		argv = append(append([]string{}, m.cfg.Pager...), txt)
	}
	c := exec.Command(argv[0], argv[1:]...)
	name := run.Name + "'s output"
	return m, tea.ExecProcess(c, func(err error) tea.Msg { return execDoneMsg{name: name, err: err, viewed: true} })
}

// activate runs an item. A project with more than one way to open it asks
// which first. A job running in the background takes the terminal until
// it's left with ctrl+b d; any other job shows its output.
func (m Model) activate(it Item) (tea.Model, tea.Cmd) {
	if it.Kind == Job {
		if !jobs.Attachable(it.Name) {
			return m.showOutput(output.Run{Name: it.Name, Path: it.Job.Log})
		}
		name := it.Name
		return m, tea.ExecProcess(jobs.AttachCommand(name), func(err error) tea.Msg { return execDoneMsg{name: name, err: err, viewed: true} })
	}
	if it.Kind != Project {
		return m, m.run(it, nil)
	}
	openers := m.cfg.Projects.OpenWith
	switch len(openers) {
	case 0:
		return m, nil
	case 1:
		return m, m.run(it, openers[0].Cmd)
	}
	m.choosing, m.choice = &it, 0
	return m, nil
}

// chooseKey answers "open <project> with?": an opener's key picks it, arrows
// or h/l move, enter opens, esc or q cancels.
func (m Model) chooseKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	openers := m.cfg.Projects.OpenWith
	k := msg.String()
	for i, o := range openers {
		if k == o.KeyOrDefault() {
			m.choice = i
			return m.choose()
		}
	}
	switch k {
	case "esc", "q":
		m.choosing = nil
	case "enter":
		return m.choose()
	case "left", "h", "shift+tab", "up", "k":
		m.choice = (m.choice + len(openers) - 1) % len(openers)
	case "right", "l", "tab", "down", "j":
		m.choice = (m.choice + 1) % len(openers)
	}
	return m, nil
}

func (m Model) choose() (tea.Model, tea.Cmd) {
	it := *m.choosing
	m.choosing = nil
	return m, m.run(it, m.cfg.Projects.OpenWith[m.choice].Cmd)
}

func (m *Model) setStatus(s string, isErr bool) {
	m.status, m.statusErr = s, isErr
}

// run hands the terminal to the item's command until it exits, or opens the
// item's link. A project runs with, inside its folder.
func (m Model) run(it Item, with []string) tea.Cmd {
	var argv []string
	dir := ""
	switch it.Kind {
	case Link:
		return m.open(it.Name, it.URL)
	case Project:
		argv = with
		dir = it.Path
	default:
		argv = it.Cmd
	}
	if len(argv) == 0 {
		return nil
	}
	if it.Pause {
		argv = config.Command{Name: it.Name, Cmd: argv, Pause: true}.Argv()
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = dir
	name := it.Name
	return tea.ExecProcess(c, func(err error) tea.Msg { return execDoneMsg{name: name, err: err} })
}

// open starts the browser on its own session, so it outlives painel and its
// output stays off the screen.
func (m Model) open(name, target string) tea.Cmd {
	argv := append(append([]string{}, m.cfg.Browser...), target)
	return func() tea.Msg {
		c := exec.Command(argv[0], argv[1:]...)
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := c.Start(); err != nil {
			return openedMsg{name: name, err: err}
		}
		go c.Wait() //nolint:errcheck // nothing to do with its exit
		return openedMsg{name: name}
	}
}
