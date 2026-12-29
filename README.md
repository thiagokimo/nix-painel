# nix-painel

A terminal home screen: the tools, scripts, projects and links I use every day,
in one place. Type a name or alias and press enter. The command is `painel`.

- **tools**: nvim, yazi, btop… painel hands them the terminal and comes back
  when they exit.
- **scripts**: sysup, firmware checks… with `pause`, the output stays on screen until
  you press enter, and painel keeps it: `ctrl+o` shows the last one again. See
  [Outputs](#outputs).
- **projects**: every folder in the roots, with its git branch. Enter asks
  how to open it (nvim or Claude Code, say), `y` opens yazi.
- **links**: open in the browser.
- **jobs**: long commands running in the background, such as a system update
  on every machine at once: what step each is on, which one waits for a
  password, how each ended. Enter watches one live. See [Jobs](#jobs).

At the top, a HUD keeps an eye on the machine: battery, CPU, memory, disk,
the power profile, the network and tailnet, the NixOS generation and how old
its nixpkgs is, and how the last scripts went. See [HUD](#hud).

It's also a web page, for the browser's home and new tab page: the same
HUD, panels, prompt and keys, from the same config. See [Start page](#start-page).

## Keys

painel starts in the prompt.

| prompt              |                                     |
| ------------------- | ----------------------------------- |
| type                | filter everything, best match first |
| enter               | run the picked match; a URL opens; anything else is a web search |
| ↑ ↓ / ctrl+p ctrl+n | pick another match                  |
| tab                 | complete the name                   |
| ctrl+o              | show the last kept output           |
| esc                 | clear, then switch to navigation    |

| navigation  |                            |
| ----------- | -------------------------- |
| h j k l     | move between and in panels |
| enter       | run; on a job, watch it    |
| y           | open a project in yazi     |
| o           | show a script's or job's kept output |
| x           | dismiss a finished job     |
| ctrl+o      | show the last kept output  |
| r           | find projects again        |
| / i :       | back to the prompt         |
| q / ctrl+c  | quit                       |

Opening a project floats a dialog over the screen, which goes dim behind it:

```
╭─ open nix-config ─────────────────────  main ─╮
│ ❯ [v] nvim     nvim .                          │
│   [c] claude   claude                          │
╰─ v/c pick · ↑↓ move · enter open · esc cancel ─╯
```

Press a key, or move with ↑↓ (or j/k) and press enter; esc cancels. With one
entry in `open_with`, it just opens.

## Config

`$XDG_CONFIG_HOME/painel/config.json`, or `painel -config <file>`. Anything left
out keeps its default; a list in the file replaces the default list. See
[example/config.json](example/config.json).

| key        |                                                              |
| ---------- | ------------------------------------------------------------ |
| `user`, `host` | shown in the header; default to the current ones          |
| `theme`    | `#rrggbb` colors: fg, fg_bright, muted, border, selection, accent, red, orange, yellow, green, aqua, blue; and bg, the start page's background (painel itself keeps the terminal's) |
| `tools`, `scripts` | `{name, alias?, desc?, cmd: [...], pause?}`          |
| `projects` | `roots`, `extra` folders; `open_with`: `[{name, key?, cmd}]`, the ways to open a project (key defaults to the name's first letter); `alt`: the command for `y`. All run inside the project |
| `links`    | groups: `{name, links: [{name, alias?, url}]}`               |
| `browser`  | command that opens a URL, given as its last argument         |
| `search`   | URL prefix for text that matches nothing; `""` turns it off  |
| `terminal` | what the start page runs things in, with the command added after it; default `["xterm", "-e"]` |
| `font`     | the start page's font; default the browser's monospace       |
| `pager`    | shows a kept output, with the file as its last argument, such as `["less"]` or `["nvim", "-R"]`; default none: painel prints it to the terminal |
| `hud`      | `hosts`: tailnet machines to show online or offline; `repo`: a git folder whose branch and state to show, such as the flake the system is built from; `runners`: GitHub repositories, as `owner/name`, whose self-hosted runners to show. See [HUD](#hud) |

Aliases must be unique across everything.

## Outputs

Every tool or script with `pause` runs under `script` from util-linux, which
records what the terminal shows, prompts and answers included. painel keeps
the last run of each in `$XDG_RUNTIME_DIR/painel/output/<name>.log`: in
memory, readable only by you (the folder is 0700, the files 0600), and gone
at logout or reboot. Output can hold things such as an email address or a
code you typed, so it never goes to disk. Runs started from the start page
are kept too. Without `script` on `PATH`, commands run as before, unkept.

`ctrl+o` shows the most recent output, `o` in navigation the highlighted
script's. It's shown as plain text: no colors, and a progress bar shows only
its last state. The title says when it ran and how it exited. By default
painel clears the terminal and its scrollback, prints the output and waits
for enter, so you scroll and select it with the terminal's own scrollback and
mouse, as with any other output. Set `pager` to read it in `less` or `nvim`
instead.

## Jobs

A job is a command painel follows while it runs, in a panel at the top of
the first column and a row on the HUD:

```
● jobs sysup-t14 ✓ 2m   ● sysup-t14s ▶ home 6m   ● sysup-pi ⌨ password?   ● sysup-gaming-desktop ✗ nixos 1m
```

```
painel job start <name> -- <command...>   run it in the background
painel job run <name> -- <command...>     run it here, in this terminal
painel job list                           every job and how it's going
painel job attach <name>                  watch a background job
painel job rm <name>                      forget a finished job
```

`start` runs the command in a tmux session of its own, on painel's own tmux
server (`tmux -L painel`, without your tmux config), with the caller's
environment: its PATH, its SSH agent. Enter on the job in painel, or `painel
job attach`, hands the terminal to it: watch it, answer a prompt, then
`ctrl+b d` to come back. If the job ends while you watch, it waits for enter
before its session closes; once it's over, enter shows its output instead.
`run` is the same in the terminal you're in, for a command that starts
itself as a job: it sees `PAINEL_JOB` set to the job's name, and can check
that so it doesn't start itself again.

A line the command prints starting with `==> ` is its step, and shows next
to it (`==> nixos` shows `▶ nixos`). A job that sits for two seconds on a
line asking for a password, a passphrase or a yes or no shows `⌨` in orange:
it waits for you. A background job also says so with a desktop notification,
once each time it starts waiting, unless you're watching it already, since a
prompt like sudo's gives up after a few minutes. It goes through
`notify-send` when it's installed, or straight over D-Bus with `busctl`
otherwise; nothing shows without a notification service. A job started from
an SSH session doesn't notify, as that desktop isn't yours. A finished job shows ✓, or ✗ with the step it failed at,
until `x` dismisses it.

Each job is recorded by `script`, like a kept output (see [Outputs](#outputs)),
into `$XDG_RUNTIME_DIR/painel/jobs/<name>.log`, next to its status in
`<name>.json`: private, in memory, gone at logout. `o` shows it as text. Jobs
need `script` from util-linux, and `start` needs tmux.

## HUD

```
╭─ thiago@t14 ~ ❯ painel ───────────────────────────────── Mon 14 Dec · 13:57 ─╮
│ bat ▰▰▰▰▰▰▰▱ 85%   cpu ▱▱▱▱▱▱▱▱ 3%   mem ▰▱▱▱▱▱▱▱ 5.0G/31G                   │
│ disk ▰▰▰▰▱▱▱▱ 46%   temp 57°C                                                │
│ ● performance   ● wifi home   ● tailscale   ● t14s   ● pi   up 20m           │
│ nixos 26.11   gen 38 · 8d   nixpkgs 23d   nix-config main ✱                  │
│ ● ci nix-config idle   ● pixel-pong ▶ CI·main 3m · 1 queued                    │
│ ran vwbackup ✗ 23 4h   sysup ✓ 2d                                            │
╰──────────────────────────────────────────────────────────────────────────────╯
```

Green is fine, orange worth a look, red needs doing: a battery under 15%, a
host that's offline, a script that failed. The power profile turns orange on
power-saver, nixpkgs after two weeks (red after a month), the repo when it
has changes or is behind. `⟳ reboot pending` shows when a switch changed the
kernel or initrd since boot.

The `ci` row has a chip per repository in `hud.runners`, as GitHub sees it:
`idle` in green; aqua `▶ workflow·branch 3m` while a run is going (the
longest running one, `+n` for the others); `n queued` for runs waiting, orange
when nothing is running to take them; `k/n off` in orange when some runners
are offline, and red `offline` when none is online, even if the service on
the runner's machine is up but can't reach GitHub. `?` means GitHub couldn't
be asked: offline, or `gh` isn't logged in. It's read every minute with `gh
api`, three calls per repository, and listing a repository's runners needs
admin access to it.

It's read every 2 seconds, the slower things (commands, the disk, the
system) every 30 and after anything painel runs. Everything comes from
`/sys`, `/proc` and `/run`, or from `powerprofilesctl`, `nmcli`,
`tailscale`, `git` and `gh` when they're installed; whatever a machine doesn't have
is left out. The jobs are read every time. "ran" lists the kept outputs (see [Outputs](#outputs)), so it
covers runs since login. On a screen too small to keep the panels usable,
the one-line header shows instead.

## Start page

`painel page <dir>` writes painel as a web page into `dir`: open
`dir/index.html` as the browser's home and new tab page. It has the same
panels, prompt and keys, and reads the same config; the project list is as
of when it was written, so write it again when projects or branches change.

Links open in the tab. Tools, scripts and projects are `launch:` links
(`launch:tool/nvim`, `launch:project/nix-config/claude`), which the browser
hands to `xdg-open`; register `painel launch %u` as the handler for
`x-scheme-handler/launch`. It runs them in `terminal`, and only what the config
lists: a tool or script by name, or a project by name among the folders
painel finds, with one of its openers. A link can't name any other command or
folder.

Chrome asks before opening a `launch:` link unless the `AutoLaunchProtocolsFromOrigins`
policy allows `launch` from `file://*`.

The page's HUD shows the same chips as painel's. A page can't read the
machine, so `painel hud` does: it runs until stopped and rewrites
`$XDG_RUNTIME_DIR/painel/hud.js` every 5 seconds, which the page loads again
just as often. When the readings are more than 20 seconds old, the HUD dims.

## Nix

```nix
inputs.painel.url = "github:thiagokimo/nix-painel";

# Home Manager
imports = [inputs.painel.homeManagerModules.default];
programs.painel = {
  enable = true;
  settings = { /* same keys as config.json */ };
  # The start page in ~/.local/share/painel/startpage, written at every
  # switch, when a project folder appears or goes, and every 10 minutes; and
  # `painel launch` as the launch: handler (needs xdg.mimeApps.enable); and
  # the painel-hud user service for its HUD.
  startpage.enable = true;
};
```

`go install github.com/thiagokimo/nix-painel/cmd/painel@latest`, or `nix run`, `nix develop`, and `nix flake check` (builds and runs the tests).
