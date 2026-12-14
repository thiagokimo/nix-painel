# Home Manager module: installs painel and writes its config from Nix.
#
#   programs.painel = {
#     enable = true;
#     settings.scripts = [{ name = "sysup"; alias = "su"; cmd = ["sysup"]; pause = true; }];
#     startpage.enable = true;
#   };
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.programs.painel;
  json = pkgs.formats.json {};

  configFile = "${config.xdg.configHome}/painel/config.json";
  painel = "${lib.getExe cfg.package} -config ${lib.escapeShellArg configFile}";
  writePage = "${painel} page ${lib.escapeShellArg cfg.startpage.dir}";

  home = path: lib.replaceStrings ["~/"] ["${config.home.homeDirectory}/"] path;
  roots = cfg.settings.projects.roots or ["~/Projects"];
in {
  options.programs.painel = {
    enable = lib.mkEnableOption "painel, a terminal home screen";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "painel.packages.\${system}.default";
      description = "The painel package.";
    };

    settings = lib.mkOption {
      inherit (json) type;
      default = {};
      description = ''
        Written to $XDG_CONFIG_HOME/painel/config.json. See the README for the
        keys; anything left out keeps painel's default.
      '';
    };

    startpage = {
      enable = lib.mkEnableOption ''
        the start page: painel as a web page, for a browser's home and new tab
        page. It's written to `dir` at every switch, when a project folder
        appears or goes, and every 10 minutes for the branches; a user
        service, painel-hud, keeps its HUD fresh. Its tools,
        scripts and projects are launch: links, which `painel launch` runs; that
        handler is registered in xdg.mimeApps, so it needs xdg.mimeApps.enable'';

      dir = lib.mkOption {
        type = lib.types.str;
        default = "${config.xdg.dataHome}/painel/startpage";
        defaultText = lib.literalExpression ''"''${config.xdg.dataHome}/painel/startpage"'';
        description = "Where the page is written; open index.html in it.";
      };
    };
  };

  config = lib.mkIf cfg.enable (lib.mkMerge [
    {
      home.packages = [cfg.package];
      xdg.configFile."painel/config.json" = lib.mkIf (cfg.settings != {}) {
        source = json.generate "painel-config.json" cfg.settings;
      };
    }

    (lib.mkIf cfg.startpage.enable {
      # After the config is linked, so the page matches it. A page that can't
      # be written warns rather than failing the switch.
      home.activation.painelStartpage = lib.hm.dag.entryAfter ["linkGeneration"] ''
        run ${writePage} || echo "painel: couldn't write the start page" >&2
      '';

      systemd.user = {
        services.painel-startpage = {
          Unit.Description = "Write painel's start page";
          Service = {
            Type = "oneshot";
            ExecStart = writePage;
          };
          Install.WantedBy = ["default.target"];
        };
        # A project folder added or removed in a root.
        paths.painel-startpage = {
          Unit.Description = "Watch the project folders for painel's start page";
          Path.PathChanged = map home roots;
          Install.WantedBy = ["default.target"];
        };
        # The HUD's readings, written every few seconds to hud.js in the
        # runtime folder (memory only), where the page loads them from.
        services.painel-hud = {
          Unit.Description = "Keep the HUD on painel's start page fresh";
          Service = {
            ExecStart = "${painel} hud";
            Restart = "on-failure";
            RestartSec = 5;
          };
          Install.WantedBy = ["default.target"];
        };
        # Branches change without the folders changing.
        timers.painel-startpage = {
          Unit.Description = "Refresh the branches on painel's start page";
          Timer = {
            OnStartupSec = "1min";
            OnUnitActiveSec = "10min";
          };
          Install.WantedBy = ["timers.target"];
        };
      };

      xdg.desktopEntries.painel-launch = {
        name = "painel launcher";
        exec = "${painel} launch %u";
        noDisplay = true;
        terminal = false;
        mimeType = ["x-scheme-handler/launch"];
      };
      xdg.mimeApps.defaultApplications."x-scheme-handler/launch" = ["painel-launch.desktop"];
    })
  ]);
}
