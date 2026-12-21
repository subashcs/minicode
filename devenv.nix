{ pkgs, ... }:

{
  # https://devenv.sh/packages/
  packages = [
    pkgs.git
    pkgs.gnumake
    pkgs.ripgrep # the code_search tool shells out to rg
  ];

  # https://devenv.sh/languages/
  # go.mod needs Go 1.24.2 or newer; the rolling nixpkgs input provides it.
  languages.go.enable = true;

  enterShell = ''
    echo "minicode dev shell"
    go version
    rg --version | head -n 1
    echo "Run: make run | make check | make build"
  '';

  # https://devenv.sh/tests/
  enterTest = ''
    test -z "$(gofmt -l cmd internal)"
    go vet ./cmd/... ./internal/...
    go test ./cmd/... ./internal/...
    rg --version
  '';
}
