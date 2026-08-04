{
  description = "flakeguard - detect ownership changes of GitHub flake inputs";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAll = f: nixpkgs.lib.genAttrs systems (s: f nixpkgs.legacyPackages.${s});
    in
    {
      packages = forAll (pkgs: {
        default = pkgs.buildGoModule {
          pname = "flakeguard";
          version = "0.2.0";
          src = ./.;

          # The project has no external dependencies, only the Go standard
          # library. Hence null: there is nothing to vendor.
          vendorHash = null;

          meta = with pkgs.lib; {
            description = "Detects ownership changes of GitHub accounts referenced in flake.lock";
            license = licenses.mit;
            mainProgram = "flakeguard";
          };
        };
      });

      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = [ pkgs.go pkgs.gopls pkgs.gh ];
        };
      });

      apps = forAll (pkgs: {
        default = {
          type = "app";
          program = "${self.packages.${pkgs.system}.default}/bin/flakeguard";
        };
      });
    };
}
