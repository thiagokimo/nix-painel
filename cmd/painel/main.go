// painel: a terminal home screen for the tools, scripts, projects and links
// used every day. Type a name or alias and press enter.
//
//	painel              the home screen
//	painel page <dir>   write the start page, painel as a web page, into dir
//	painel launch <url> run a start page launch: link in the terminal
//	painel hud          keep the start page's HUD fresh, until stopped
//	painel job ...      run and follow long commands (painel job -h)
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/hud"
	"github.com/thiagokimo/nix-painel/internal/launch"
	"github.com/thiagokimo/nix-painel/internal/startpage"
	"github.com/thiagokimo/nix-painel/internal/ui"
)

var version = "dev"

func main() {
	path := flag.String("config", config.DefaultPath(), "config file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: painel [-config file] [page <dir> | launch <url> | hud | job ...]\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Println("painel", version)
		return
	}

	// Jobs don't need the config: they run from scripts, on machines
	// that may not have one.
	if args := flag.Args(); len(args) > 0 && args[0] == "job" {
		os.Exit(job(args[1:]))
	}

	cfg, err := config.Load(*path)
	if err != nil {
		fail(err)
	}

	args := flag.Args()
	switch {
	case len(args) == 0:
		if _, err := tea.NewProgram(ui.New(cfg), tea.WithAltScreen()).Run(); err != nil {
			fail(err)
		}
	case args[0] == "page" && len(args) == 2:
		if err := startpage.Write(args[1], cfg); err != nil {
			fail(err)
		}
	case args[0] == "launch" && len(args) == 2:
		self, err := os.Executable()
		if err != nil {
			fail(err)
		}
		c, err := launch.Command(cfg, self, args[1])
		if err != nil {
			fail(err)
		}
		if err := c.Start(); err != nil {
			fail(err)
		}
		c.Process.Release() //nolint:errcheck // it runs on in its own session
	case args[0] == "hud" && len(args) == 1:
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := hud.Serve(ctx, hud.NewCollector(cfg.HUD), hud.File(), 5*time.Second); err != nil {
			fail(err)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "painel:", err)
	os.Exit(1)
}
