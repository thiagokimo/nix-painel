package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/hud"
	"github.com/thiagokimo/nix-painel/internal/jobs"
	"github.com/thiagokimo/nix-painel/internal/output"
)

func testConfig(t *testing.T) config.Config {
	cfg := config.Default()
	cfg.User, cfg.Host = "thiago", "t14"
	cfg.Tools = []config.Command{
		{Name: "nvim", Alias: "v", Cmd: []string{"nvim"}},
		{Name: "yazi", Alias: "y", Cmd: []string{"yazi"}},
		{Name: "btop", Alias: "top", Cmd: []string{"btop"}},
	}
	cfg.Scripts = []config.Command{
		{Name: "sysup", Alias: "su", Desc: "pull, rebuild, firmware", Cmd: []string{"sysup"}, Pause: true},
		{Name: "flakeup", Alias: "fu", Desc: "update inputs through a PR", Cmd: []string{"flakeup"}, Pause: true},
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nix-config"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Projects.Roots = []string{root}
	cfg.Projects.OpenWith = []config.Opener{
		{Name: "nvim", Key: "v", Cmd: []string{"nvim", "."}},
		{Name: "claude", Cmd: []string{"claude"}},
	}
	cfg.Links = []config.LinkGroup{{Name: "dev", Links: []config.Link{
		{Name: "github", Alias: "gh", URL: "https://github.com"},
		{Name: "noogle", Alias: "ng", URL: "https://noogle.dev"},
	}}}
	return cfg
}

func names(m Model, idx []int) []string {
	var out []string
	for _, i := range idx {
		out = append(out, m.items[i].Name)
	}
	return out
}

func TestMatchPutsAliasFirst(t *testing.T) {
	m := New(testConfig(t))
	got := names(m, match(m.items, "y"))
	if len(got) == 0 || got[0] != "yazi" {
		t.Fatalf("alias y should rank yazi first: %v", got)
	}
	got = names(m, match(m.items, "su"))
	if got[0] != "sysup" {
		t.Fatalf("alias su: %v", got)
	}
	got = names(m, match(m.items, "flk"))
	if len(got) != 1 || got[0] != "flakeup" {
		t.Fatalf("fuzzy flk: %v", got)
	}
	if match(m.items, "  ") != nil {
		t.Fatal("blank query should match nothing")
	}
}

func TestAsURL(t *testing.T) {
	for in, want := range map[string]string{
		"github.com":       "https://github.com",
		"t14s:8096":        "",
		"pi.lan:8080/x":    "https://pi.lan:8080/x",
		"http://t14s:8096": "http://t14s:8096",
		"how to nix":       "",
		"nvim":             "",
	} {
		got, ok := asURL(in)
		if want == "" && ok || want != "" && got != want {
			t.Errorf("asURL(%q) = %q, %v", in, got, ok)
		}
	}
}

func key(s string) tea.KeyMsg {
	switch s {
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		next, _ := m.Update(key(k))
		m = next.(Model)
	}
	return m
}

func TestPromptAndNormalMode(t *testing.T) {
	m := New(testConfig(t))
	m = press(m, "f", "l", "a")
	if m.mode != modePrompt || len(m.matches) == 0 || m.items[m.matches[0]].Name != "flakeup" {
		t.Fatalf("typing should filter to flakeup: %v", names(m, m.matches))
	}
	m = press(m, "tab")
	if m.input.Value() != "flakeup" {
		t.Errorf("tab should complete, got %q", m.input.Value())
	}
	m = press(m, "esc")
	if m.input.Value() != "" || m.mode != modePrompt {
		t.Error("first esc clears the prompt")
	}
	m = press(m, "esc")
	if m.mode != modeNormal {
		t.Error("second esc goes to normal mode")
	}
	m = press(m, "j", "j")
	if p := m.panels[m.focus]; p.kind != Tool || p.cursor != 2 {
		t.Errorf("j should move down tools: %+v", p)
	}
	m = press(m, "l")
	if m.panels[m.focus].kind != Script {
		t.Error("l should move to the next panel")
	}
	m = press(m, "/")
	if m.mode != modePrompt {
		t.Error("/ goes back to the prompt")
	}
}

func TestEnterRunsCommand(t *testing.T) {
	m := New(testConfig(t))
	m = press(m, "s", "u")
	_, cmd := m.Update(key("enter"))
	if cmd == nil {
		t.Fatal("enter on a match should return a command")
	}
}

func TestShare(t *testing.T) {
	for _, tc := range []struct {
		wants []int
		total int
	}{
		{[]int{5, 4}, 30},
		{[]int{20, 20}, 30},
		{[]int{5, 40, 3}, 30},
		{[]int{2}, 10},
	} {
		got := share(tc.wants, tc.total)
		sum := 0
		for _, v := range got {
			sum += v
		}
		if sum != tc.total {
			t.Errorf("share(%v, %d) = %v, sums to %d", tc.wants, tc.total, got, sum)
		}
	}
	if got := share([]int{5, 40}, 30); got[0] != 5 {
		t.Errorf("a panel that fits should get what it needs: %v", got)
	}
}

// testSnap is a reading with every row of the HUD in it.
func testSnap() hud.Snapshot {
	now := time.Date(2026, 11, 26, 14, 32, 0, 0, time.UTC)
	return hud.Snapshot{
		Time: now, Battery: &hud.Battery{Percent: 78, Charging: true, Plugged: true},
		CPU: 0.21, MemUsed: 9 << 30, MemTotal: 31 << 30, DiskUsed: 200 << 30, DiskTotal: 470 << 30, TempC: 55,
		Uptime: 3 * time.Hour, Profile: "power-saver", Net: "a very long wifi network name indeed",
		Tailscale: "Running", Hosts: []hud.Host{{Name: "t14s", Known: true, Online: true}, {Name: "pi", Known: true}},
		NixOS: "26.11", Nixpkgs: now.AddDate(0, 0, -9), Generation: 38, GenTime: now.AddDate(0, 0, -2), RebootPending: true,
		Repo: &hud.Repo{Name: "nix-config", Branch: "main", Dirty: true},
		Runs: []hud.Run{{Name: "sysup", Time: now.Add(-time.Hour), Exit: 0}, {Name: "vwbackup", Time: now.Add(-5 * time.Hour), Exit: 1}},
	}
}

func TestHUDTakesTheHeadersPlace(t *testing.T) {
	m := New(testConfig(t))
	next, _ := m.Update(hudMsg(testSnap()))
	next, _ = next.(Model).Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m = next.(Model)
	lines := strings.Split(m.View(), "\n")
	if !strings.HasPrefix(lines[0], "╭─") || !strings.Contains(lines[0], "painel") || !strings.Contains(lines[0], "Thu 26 Nov · 14:32") {
		t.Errorf("HUD top border: %q", lines[0])
	}
	all := strings.Join(lines[:8], "\n")
	for _, want := range []string{"bat ▰▰▰▰▰▰▱▱ 78% ⚡", "● power-saver", "gen 38 · 2d", "⟳ reboot pending", "nix-config main ✱", "ran sysup ✓ 1h", "vwbackup ✗ 1 5h"} {
		if !strings.Contains(all, want) {
			t.Errorf("HUD lacks %q:\n%s", want, all)
		}
	}

	// Too short for it, or so narrow its rows wrap too far: the one-line
	// header comes back.
	for _, size := range [][2]int{{140, 12}, {40, 20}} {
		next, _ = m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if first := strings.Split(next.(Model).View(), "\n")[0]; strings.HasPrefix(first, "╭─") {
			t.Errorf("%v: HUD crowds the panels out: %q", size, first)
		}
	}
}

func TestViewFitsTheTerminal(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {80, 24}, {140, 40}, {200, 12}, {30, 30}, {100, 20}} {
		m := New(testConfig(t))
		next, _ := m.Update(hudMsg(testSnap()))
		m = next.(Model)
		next, _ = m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(Model)
		for _, keys := range [][]string{nil, {"g"}, {"esc", "esc", "j"}} {
			v := press(m, keys...).View()
			lines := strings.Split(v, "\n")
			if len(lines) != size[1] {
				t.Errorf("%v %v: %d lines, want %d", size, keys, len(lines), size[1])
			}
			for i, l := range lines {
				if w := lipgloss.Width(l); w > size[0] {
					t.Errorf("%v %v: line %d is %d wide: %q", size, keys, i, w, l)
				}
			}
		}
	}
}

func TestProjectAsksHowToOpen(t *testing.T) {
	m := New(testConfig(t))
	m = press(m, "n", "i", "x", "-")
	next, cmd := m.Update(key("enter"))
	m = next.(Model)
	if cmd != nil || m.choosing == nil || m.choosing.Name != "nix-config" {
		t.Fatalf("enter on a project should ask first: choosing=%v cmd=%v", m.choosing, cmd != nil)
	}
	if v := m.View(); v != "" {
		t.Fatal("no size yet, so no view")
	}
	m = press(m, "j")
	if m.choice != 1 {
		t.Errorf("j should move to claude, got %d", m.choice)
	}
	m = press(m, "k")
	if m.choice != 0 {
		t.Errorf("k should move back to nvim, got %d", m.choice)
	}
	m = press(m, "esc")
	if m.choosing != nil {
		t.Fatal("esc should cancel")
	}

	m = press(m, "n", "i", "x", "-", "enter")
	next, cmd = m.Update(key("c"))
	m = next.(Model)
	if cmd == nil || m.choosing != nil {
		t.Fatal("c should open with claude")
	}
}

func TestSingleOpenerDoesNotAsk(t *testing.T) {
	cfg := testConfig(t)
	cfg.Projects.OpenWith = cfg.Projects.OpenWith[:1]
	m := press(New(cfg), "n", "i", "x", "-")
	next, cmd := m.Update(key("enter"))
	if next.(Model).choosing != nil || cmd == nil {
		t.Fatal("one opener should run straight away")
	}
}

func TestChooserFits(t *testing.T) {
	for _, w := range []int{30, 80, 140} {
		m := New(testConfig(t))
		next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		m = press(next.(Model), "n", "i", "x", "-", "enter")
		v := m.View()
		if !strings.Contains(v, "open nix-config") && w >= 40 {
			t.Errorf("%d: dialog not shown", w)
		}
		if n := len(strings.Split(v, "\n")); n != 20 {
			t.Errorf("%d: %d lines, want 20", w, n)
		}
		for i, l := range strings.Split(v, "\n") {
			if lw := lipgloss.Width(l); lw > w {
				t.Errorf("%d: line %d is %d wide", w, i, lw)
			}
		}
	}
}

func TestDialogFloatsInTheMiddle(t *testing.T) {
	m := New(testConfig(t))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m = press(next.(Model), "n", "i", "x", "-", "enter")
	lines := strings.Split(m.View(), "\n")
	top := -1
	for i, l := range lines {
		if strings.Contains(l, "╭─ open nix-config") {
			top = i
		}
	}
	if top < 6 || top > 14 {
		t.Fatalf("dialog top edge at line %d, want it near the middle", top)
	}
	if !strings.Contains(lines[top+1], "[v] nvim") || !strings.Contains(lines[top+2], "[c] claude") {
		t.Errorf("openers not one per line:\n%s\n%s", lines[top+1], lines[top+2])
	}
	if !strings.Contains(lines[top+3], "esc cancel") {
		t.Errorf("keys not on the bottom edge: %s", lines[top+3])
	}
	// The screen behind is still there, around the dialog.
	if !strings.Contains(lines[0], "painel") {
		t.Errorf("header gone: %q", lines[0])
	}
}

func TestOutputKeysWithNothingKept(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	m := New(testConfig(t))
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	m = next.(Model)
	if cmd != nil || !m.statusErr || !strings.Contains(m.status, "no output kept") {
		t.Errorf("ctrl+o with nothing kept: status %q, cmd %v", m.status, cmd != nil)
	}
	// o on a tool, which doesn't pause, then on sysup, which has run never.
	m = press(m, "esc")
	m = press(m, "o")
	if !strings.Contains(m.status, "doesn't keep its output") {
		t.Errorf("o on nvim: %q", m.status)
	}
	m = press(m, "l", "o")
	if !strings.Contains(m.status, "no output kept for sysup") {
		t.Errorf("o on sysup: %q", m.status)
	}
}

func TestOutputKeysShowTheKeptOutput(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if err := os.MkdirAll(output.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output.Path("sysup"), []byte("done\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(testConfig(t))
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	if cmd == nil {
		t.Fatal("ctrl+o should show sysup's output")
	}
	text, err := os.ReadFile(strings.TrimSuffix(output.Path("sysup"), ".log") + ".txt")
	if err != nil || string(text) != "done\n" {
		t.Errorf("text copy: %q, %v", text, err)
	}
}

func TestJobsPanel(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no tmux: nothing is attachable
	dir := jobs.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jobs.LogPath(dir, "sysup-pi"), []byte("==> nixos\r\nfailed\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sysup-pi.json"), []byte(`{"name":"sysup-pi","exit":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	m := New(testConfig(t))
	snap := testSnap()
	snap.Jobs = jobs.NewReader(dir).List(snap.Time)
	next, _ := m.Update(hudMsg(snap))
	next, _ = next.(Model).Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m = next.(Model)
	if m.panels[0].kind != Job {
		t.Fatalf("jobs panel missing")
	}
	view := m.View()
	for _, want := range []string{"jobs 1", "sysup-pi", "✗ exit 1 · nixos"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}

	// The same jobs again keep the layout; enter on a finished one shows
	// its output, x forgets it.
	next, _ = m.Update(hudMsg(snap))
	m = next.(Model)
	m = press(m, "esc")
	if m.panels[m.focus].kind != Job {
		t.Fatal("jobs that show up should take the focus")
	}
	if !strings.Contains(m.footer(), "x dismiss") {
		t.Errorf("footer: %q", m.footer())
	}
	if _, cmd := m.Update(key("enter")); cmd == nil {
		t.Error("enter on a finished job should show its output")
	}
	m = press(m, "x")
	if m.panels[0].kind == Job || !strings.Contains(m.status, "dismissed") {
		t.Errorf("x: status %q", m.status)
	}
	if _, err := os.Stat(jobs.LogPath(dir, "sysup-pi")); !os.IsNotExist(err) {
		t.Error("log left behind")
	}
}
