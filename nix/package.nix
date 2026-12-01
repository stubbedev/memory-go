{self, ...}: {
  perSystem = {
    inputs',
    lib,
    pkgs,
    ...
  }: {
    packages.default = (pkgs.buildGoModule.override {go = inputs'.devtools.packages.go;}) {
      pname = "memory-go";
      version = "0-unstable-${self.lastModifiedDate or "0"}";

      src = lib.fileset.toSource {
        root = ../.;
        fileset = lib.fileset.difference (lib.fileset.gitTracked ../.) (
          lib.fileset.unions [
            ../flake.nix
            ../flake.lock
            ../nix
          ]
        );
      };

      vendorHash = "sha256-sZvSpUuNObRiDskCKAyiSuott8OpN+fGpU39FeW2ai4=";

      env.CGO_ENABLED = 0;

      doCheck = true;

      meta = {
        description = "Typed off-heap memory and containers for Go without cgo";
        homepage = "https://github.com/stubbedev/memory-go";
        license = lib.licenses.mit;
        platforms = lib.platforms.unix;
      };
    };
  };
}
