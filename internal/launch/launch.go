// Package launch runs what the start page's launch: links ask for, in the
// configured terminal. Only entries in the config run: a tool or script by
// name, a project by name among the folders painel finds, with one of its
// openers. A link can't name a command or a folder of its own.
//
//	launch:painel                  painel itself
//	launch:tool/nvim               a tool
//	launch:script/sysup            a script
//	launch:project/nix-config/nvim a project, with an opener from open_with
//	launch:project/nix-config/alt  a project, with alt
package launch

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"syscall"

	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/projects"
)

var part = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Command returns the command a launch: URL runs, without starting it. self
// is painel's own path, for launch:painel.
func Command(cfg config.Config, self, url string) (*exec.Cmd, error) {
	rest, ok := strings.CutPrefix(url, "launch:")
	if !ok {
		return nil, fmt.Errorf("not a launch link: %s", url)
	}
	rest = strings.TrimSuffix(strings.TrimPrefix(rest, "//"), "/")
	parts := strings.Split(rest, "/")
	for _, p := range parts {
		if !part.MatchString(p) {
			return nil, fmt.Errorf("not a launch link: %s", url)
		}
	}

	argv, dir, err := resolve(cfg, self, parts)
	if err != nil {
		return nil, err
	}
	full := append(append([]string{}, cfg.Terminal...), argv...)
	c := exec.Command(full[0], full[1:]...)
	c.Dir = dir
	// Its own session, so it outlives the browser's handler.
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return c, nil
}

func resolve(cfg config.Config, self string, parts []string) (argv []string, dir string, err error) {
	kind, args := parts[0], parts[1:]
	switch {
	case kind == "painel" && len(args) == 0:
		return []string{self}, "", nil
	case (kind == "tool" || kind == "script") && len(args) == 1:
		list := cfg.Tools
		if kind == "script" {
			list = cfg.Scripts
		}
		for _, c := range list {
			if c.Name == args[0] {
				return c.Argv(), "", nil
			}
		}
		return nil, "", fmt.Errorf("no %s named %s", kind, args[0])
	case kind == "project" && len(args) == 2:
		var path string
		for _, p := range projects.Discover(cfg.Projects.Roots, cfg.Projects.Extra) {
			if p.Name == args[0] {
				path = p.Path
				break
			}
		}
		if path == "" {
			return nil, "", fmt.Errorf("no project named %s", args[0])
		}
		if args[1] == "alt" {
			if len(cfg.Projects.Alt) == 0 {
				return nil, "", fmt.Errorf("projects.alt is empty")
			}
			return cfg.Projects.Alt, path, nil
		}
		for _, o := range cfg.Projects.OpenWith {
			if o.Name == args[1] {
				return o.Cmd, path, nil
			}
		}
		return nil, "", fmt.Errorf("no opener named %s", args[1])
	}
	return nil, "", fmt.Errorf("not a launch link: launch:%s", strings.Join(parts, "/"))
}
