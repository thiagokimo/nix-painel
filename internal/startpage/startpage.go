// Package startpage writes painel as a web page, for a browser's home and new
// tab page: the same panels, prompt and keys, from the same config.
//
// index.html, style.css and startpage.js are fixed. config.js (the entries),
// theme.css (the colors and font) and projects.js (the project folders and
// their branches) come from the config, so the page is written again when the
// config changes and whenever the project list should be fresh. The HUD's
// readings come from hud.js, which `painel hud` keeps fresh in the runtime
// folder; the page loads it again every few seconds.
//
// Links open in the browser's tab. Tools, scripts and projects are launch:
// links, which `painel launch` runs in the terminal.
package startpage

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/hud"
	"github.com/thiagokimo/nix-painel/internal/projects"
)

//go:embed page
var page embed.FS

type entry struct {
	Name  string `json:"name"`
	Alias string `json:"alias"`
	Desc  string `json:"desc"`
}

type link struct {
	Name  string `json:"name"`
	Alias string `json:"alias"`
	URL   string `json:"url"`
}

type group struct {
	Name  string `json:"name"`
	Links []link `json:"links"`
}

type opener struct {
	Name string `json:"name"`
	Key  string `json:"key"`
	Cmd  string `json:"cmd"`
}

type project struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

// pageConfig is window.PAINEL, what startpage.js reads.
type pageConfig struct {
	User     string   `json:"user"`
	Host     string   `json:"host"`
	Search   string   `json:"search"`
	Tools    []entry  `json:"tools"`
	Scripts  []entry  `json:"scripts"`
	Links    []group  `json:"links"`
	OpenWith []opener `json:"openWith"`
	HasAlt   bool     `json:"hasAlt"`
	AltName  string   `json:"altName"`
	// Hud is the file:// URL of hud.js, which `painel hud` keeps fresh.
	Hud string `json:"hud"`
}

func entries(cmds []config.Command) []entry {
	out := []entry{}
	for _, c := range cmds {
		out = append(out, entry{c.Name, c.Alias, c.Desc})
	}
	return out
}

func newPageConfig(cfg config.Config) pageConfig {
	pc := pageConfig{
		User:     cfg.User,
		Host:     cfg.Host,
		Search:   cfg.Search,
		Tools:    entries(cfg.Tools),
		Scripts:  entries(cfg.Scripts),
		Links:    []group{},
		OpenWith: []opener{},
		HasAlt:   len(cfg.Projects.Alt) > 0,
		AltName:  "alt",
		Hud:      (&url.URL{Scheme: "file", Path: hud.File()}).String(),
	}
	if pc.HasAlt {
		pc.AltName = cfg.Projects.Alt[0]
	}
	for _, g := range cfg.Links {
		out := group{Name: g.Name, Links: []link{}}
		for _, l := range g.Links {
			out.Links = append(out.Links, link{l.Name, l.Alias, l.URL})
		}
		pc.Links = append(pc.Links, out)
	}
	for _, o := range cfg.Projects.OpenWith {
		pc.OpenWith = append(pc.OpenWith, opener{o.Name, o.Key, strings.Join(o.Cmd, " ")})
	}
	return pc
}

var color = regexp.MustCompile(`^#[0-9A-Fa-f]{3,8}$`)

func themeCSS(cfg config.Config) (string, error) {
	t := cfg.Theme
	vars := []struct{ name, value string }{
		{"bg", t.Bg}, {"fg", t.Fg}, {"fg-bright", t.FgBright}, {"muted", t.Muted},
		{"border", t.Border}, {"selection", t.Selection}, {"accent", t.Accent},
		{"red", t.Red}, {"orange", t.Orange}, {"yellow", t.Yellow},
		{"green", t.Green}, {"aqua", t.Aqua}, {"blue", t.Blue},
	}
	var b strings.Builder
	b.WriteString(":root {\n  color-scheme: dark;\n")
	for _, v := range vars {
		if !color.MatchString(v.value) {
			return "", fmt.Errorf("theme.%s: %q isn't a #rrggbb color", strings.ReplaceAll(v.name, "-", "_"), v.value)
		}
		fmt.Fprintf(&b, "  --%s: %s;\n", v.name, v.value)
	}
	font := "monospace"
	if cfg.Font != "" {
		// A CSS string: \ and " escaped, and no line breaks to end it early.
		font = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "\r", " ").Replace(cfg.Font) + `"`
	}
	fmt.Fprintf(&b, "  --font: %s;\n}\n", font)
	return b.String(), nil
}

// script is a JS file that sets window.<name> to v. json.Marshal escapes <, >
// and &, so nothing in the config can end the script.
func script(name string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "window.%s = %s;\n", name, data), nil
}

// Write writes the page into dir, creating it. Each file is replaced whole, so
// a browser loading the page never reads half of one.
func Write(dir string, cfg config.Config) error {
	files := map[string][]byte{}

	err := fs.WalkDir(page, "page", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := page.ReadFile(path)
		files[filepath.Base(path)] = data
		return err
	})
	if err != nil {
		return err
	}

	css, err := themeCSS(cfg)
	if err != nil {
		return err
	}
	files["theme.css"] = []byte(css)

	if files["config.js"], err = script("PAINEL", newPageConfig(cfg)); err != nil {
		return err
	}
	list := []project{}
	for _, p := range projects.Discover(cfg.Projects.Roots, cfg.Projects.Extra) {
		list = append(list, project{p.Name, p.Path, p.Branch})
	}
	if files["projects.js"], err = script("PAINEL_PROJECTS", list); err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range files {
		tmp := filepath.Join(dir, "."+name+".tmp")
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}
