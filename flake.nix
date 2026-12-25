{
  description = "promptus: a fish-like interactive layer for bash";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      # flakes do not see git tags: releases are versioned by goreleaser
      version = "0-unstable-${builtins.substring 0 8 (self.lastModifiedDate or "19700101")}-${self.shortRev or self.dirtyShortRev or "unknown"}";
    in
    {
      packages = forAllSystems (pkgs: {
        default = pkgs.buildGoModule {
          pname = "promptus";
          inherit version;
          src = self;
          vendorHash = "sha256-tn+FVveoU5j+PDChxq1LENW9i4JNDaAHF28W2vjpPwA=";
          subPackages = [ "." ];
          ldflags = [
            "-s"
            "-w"
            "-X main.version=${version}"
          ];
          checkFlags = [ "-short" ]; # the end-to-end tests need tmux
          meta = {
            description = "Fish-like line editing for bash: suggestions, highlighting, completion, fuzzy history search";
            homepage = "https://github.com/jim-ww/promptus";
            license = pkgs.lib.licenses.gpl3Only;
            mainProgram = "promptus";
          };
        };
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            bashInteractive
            tmux
            goreleaser
          ];
        };
      });

      homeManagerModules.default =
        {
          config,
          lib,
          pkgs,
          ...
        }:
        let
          cfg = config.programs.promptus;
        in
        {
          options.programs.promptus = {
            enable = lib.mkEnableOption "promptus, a fish-like interactive layer for bash";
            package = lib.mkOption {
              type = lib.types.package;
              default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
              defaultText = lib.literalExpression "promptus.packages.\${system}.default";
              description = "The promptus package.";
            };
            enableBashIntegration = lib.mkOption {
              type = lib.types.bool;
              default = true;
              description = "Start promptus in interactive bash, at the end of .bashrc.";
            };
            settings = lib.mkOption {
              type = lib.types.attrsOf lib.types.str;
              default = { };
              example = {
                AUTOSUGGEST = "0";
                HL_COMMAND = "1;32";
              };
              description = "PROMPTUS_* variables, without the prefix, set before promptus starts.";
            };
          };

          config = lib.mkIf cfg.enable {
            home.packages = [ cfg.package ];
            # last: bind -x widgets and PROMPT_COMMAND set before it are kept
            programs.bash.initExtra = lib.mkIf cfg.enableBashIntegration (
              lib.mkOrder 2000 (
                lib.concatStrings (
                  lib.mapAttrsToList (k: v: "PROMPTUS_${k}=${lib.escapeShellArg v}\n") cfg.settings
                )
                + ''
                  eval "$(${lib.getExe cfg.package} init bash)"
                ''
              )
            );
          };
        };
    };
}
