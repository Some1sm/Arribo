{
  description = "Arribo! — Real-time Catalonia transit platform (Go server, TypeScript frontend, AI-led dev shell)";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    {
      self,
      nixpkgs,
      flake-utils,
    }:

    flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = import nixpkgs {
          inherit system;
        };

        goPkg = pkgs.go_1_26 or pkgs.go;
        nodePkg = pkgs.nodejs_22;
        pythonPkg = pkgs.python312 or pkgs.python3;

        arriboBootstrap = pkgs.writeShellScriptBin "arribo-bootstrap" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          cd "$root"

          echo "Installing Node dev dependencies (ESLint)..."
          npm ci

          echo "Installing the frontend's dependencies (web/)..."
          (cd web && npm ci)

          echo "Downloading Go modules..."
          (cd app && go mod download)

          echo "Bootstrap complete."
        '';

        arriboLint = pkgs.writeShellScriptBin "arribo-lint" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          cd "$root"

          echo "==> JS syntax check"
          npm run test:syntax

          echo "==> ESLint (--max-warnings 0)"
          npm run lint

          echo "==> web/ typecheck & lint"
          (cd web && npm run typecheck && npm run lint)

          echo "==> Docs link & script check"
          node scripts/docs_check.js

          echo "==> Go fmt & vet"
          (
            cd app
            unformatted="$(gofmt -l .)"
            if [ -n "$unformatted" ]; then
              echo "gofmt needed on:"
              echo "$unformatted"
              exit 1
            fi
            CGO_ENABLED=1 go vet ./...
          )

          echo "All lint checks passed."
        '';

        arriboTestJs = pkgs.writeShellScriptBin "arribo-test-js" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          cd "$root"

          if [ "$#" -gt 0 ]; then
            exec node "$@"
          fi
          npm test
          cd web
          exec npm test
        '';

        arriboTestGo = pkgs.writeShellScriptBin "arribo-test-go" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          cd "$root/app"

          # Without a package or a flag: what the deploy runs, faster than go test.
          case "$*" in "" | "--race") exec sh test.sh "$@" ;; esac
          if [ "$1" = "--race" ]; then
            shift
            exec env CGO_ENABLED=1 go test -race -count=1 "''${@:-./...}"
          fi
          exec env CGO_ENABLED=1 go test -count=1 "''${@:-./...}"
        '';

        arriboCheck = pkgs.writeShellScriptBin "arribo-check" ''
          set -euo pipefail
          arribo-lint
          arribo-test-js
          arribo-test-go
          (cd "$(git rev-parse --show-toplevel 2>/dev/null || pwd)" && node scripts/build_public.js)
          echo "All Arribo! CI parity checks passed."
        '';

        arriboDev = pkgs.writeShellScriptBin "arribo-dev" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          cd "$root"

          echo "Building the frontend into public/..."
          [ -d web/node_modules ] || (cd web && npm ci)
          node scripts/build_public.js

          echo "Building app/arribo..."
          (cd app && CGO_ENABLED=1 go build -trimpath -o arribo .)

          echo "Starting Arribo! on http://127.0.0.1:''${PORT:-3000} (ARRIBO_ROOT=$root)"
          exec env ARRIBO_ROOT="$root" TZ="''${TZ:-Europe/Madrid}" ./app/arribo "$@"
        '';

        arriboIndex = pkgs.writeShellScriptBin "arribo-index" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          exec node "$root/scripts/ai_index.js" "$@"
        '';

        arriboSizes = pkgs.writeShellScriptBin "arribo-sizes" ''
          set -euo pipefail
          root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
          exec node "$root/scripts/ai_index.js" --sizes "$@"
        '';
      in
      {
        devShells.default = pkgs.mkShell {
          packages = with pkgs; [
            goPkg
            gcc
            nodePkg
            pythonPkg
            sqlite
            ripgrep
            jq
            curl

            arriboBootstrap
            arriboLint
            arriboTestJs
            arriboTestGo
            arriboCheck
            arriboDev
            arriboIndex
            arriboSizes
          ];

          env = {
            TZ = "Europe/Madrid";
            GOFLAGS = "-tags=sqlite_stat4";
            GOTOOLCHAIN = "local";
            PYTHONUNBUFFERED = "1";
            PYTHONDONTWRITEBYTECODE = "1";
          };

          shellHook = ''
            echo ""
            echo "Arribo! Dev Shell ($(go version | awk '{print $3}') | node $(node -v) | $(python3 --version))"
            echo "  arribo-bootstrap          - npm ci (root, web/) + go mod download"
            echo "  arribo-dev                - build public/ and run the Go server (PORT=3000)"
            echo "  arribo-lint               - JS syntax, ESLint, web typecheck/lint, docs, gofmt, go vet"
            echo "  arribo-test-js [file]     - run the Node and web/ test suites (or one Node file)"
            echo "  arribo-test-go [--race]   - run Go unit tests in app/"
            echo "  arribo-check              - full CI parity gate (lint + tests + build)"
            echo "  arribo-index [flags]      - AI codebase index (--search, --area, --json, --write)"
            echo "  arribo-sizes [--max N]    - check largest files / god-file ceiling"
            echo ""
          '';
        };
      }
    );
}
