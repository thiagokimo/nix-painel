package startpage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thiagokimo/nix-painel/internal/config"
)

func TestWrite(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Projects.Roots = []string{root}
	cfg.Font = `Fira "Code"`
	cfg.Links = []config.LinkGroup{{Name: "dev", Links: []config.Link{{Name: "x", URL: "https://x.test/</script>"}}}}

	dir := filepath.Join(t.TempDir(), "page")
	if err := Write(dir, cfg); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	for _, name := range []string{"index.html", "style.css", "startpage.js"} {
		if read(name) == "" {
			t.Errorf("%s is empty", name)
		}
	}
	if c := read("config.js"); !strings.HasPrefix(c, "window.PAINEL = {") || strings.Contains(c, "</script>") {
		t.Errorf("config.js: %s", c)
	}
	if c := read("config.js"); !strings.Contains(c, `"hud":"file:///run/user/1000/painel/hud.js"`) {
		t.Errorf("config.js doesn't point at hud.js in the runtime folder: %s", c)
	}
	if p := read("projects.js"); !strings.Contains(p, `"name":"app"`) {
		t.Errorf("projects.js doesn't list app: %s", p)
	}
	css := read("theme.css")
	if !strings.Contains(css, "--bg: #1d2021;") || !strings.Contains(css, `--font: "Fira \"Code\"";`) {
		t.Errorf("theme.css: %s", css)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 6 {
		t.Errorf("want 6 files, got %d", len(entries))
	}
}

func TestRefusesAColorThatIsNotOne(t *testing.T) {
	cfg := config.Default()
	cfg.Theme.Accent = "red; } body { display: none"
	if err := Write(t.TempDir(), cfg); err == nil {
		t.Error("a theme color that isn't #rrggbb should be refused")
	}
}
