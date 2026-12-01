package launch

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/thiagokimo/nix-painel/internal/config"
)

func testConfig(t *testing.T) (config.Config, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Terminal = []string{"term", "-e"}
	cfg.Tools = []config.Command{{Name: "nvim", Cmd: []string{"nvim"}}}
	cfg.Scripts = []config.Command{{Name: "sysup", Cmd: []string{"sysup"}, Pause: true}}
	cfg.Projects = config.Projects{
		Roots:    []string{root},
		OpenWith: []config.Opener{{Name: "claude", Cmd: []string{"claude"}}},
		Alt:      []string{"yazi"},
	}
	return cfg, root
}

func TestCommands(t *testing.T) {
	cfg, root := testConfig(t)
	cases := []struct {
		url  string
		argv []string
		dir  string
	}{
		{"launch:painel", []string{"term", "-e", "/bin/painel"}, ""},
		{"launch://tool/nvim/", []string{"term", "-e", "nvim"}, ""},
		{"launch:script/sysup", append([]string{"term", "-e"}, cfg.Scripts[0].Argv()...), ""},
		{"launch:project/app/claude", []string{"term", "-e", "claude"}, filepath.Join(root, "app")},
		{"launch:project/app/alt", []string{"term", "-e", "yazi"}, filepath.Join(root, "app")},
	}
	for _, c := range cases {
		cmd, err := Command(cfg, "/bin/painel", c.url)
		if err != nil {
			t.Errorf("%s: %v", c.url, err)
			continue
		}
		if !slices.Equal(cmd.Args, c.argv) || cmd.Dir != c.dir {
			t.Errorf("%s: got %q in %q, want %q in %q", c.url, cmd.Args, cmd.Dir, c.argv, c.dir)
		}
	}
	if cfg.Scripts[0].Argv()[0] != "sh" {
		t.Errorf("a paused script should run in the pause shell: %q", cfg.Scripts[0].Argv())
	}
}

func TestRefusesAnythingNotInTheConfig(t *testing.T) {
	cfg, _ := testConfig(t)
	for _, url := range []string{
		"https://example.com",
		"launch:tool/rm",
		"launch:script/nvim",
		"launch:tool/nvim/extra",
		"launch:project/app",
		"launch:project/app/nvim",
		"launch:project/../etc/claude",
		"launch:project/nope/claude",
		"launch:tool/nvim;rm",
		"launch:painel/x",
		"launch:",
	} {
		if cmd, err := Command(cfg, "/bin/painel", url); err == nil {
			t.Errorf("%s: should be refused, got %q", url, cmd.Args)
		}
	}
}
