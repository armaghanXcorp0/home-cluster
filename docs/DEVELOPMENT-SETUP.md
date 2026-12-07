# Development Setup

This guide is for contributors building HomeCluster on Linux or Windows.

## 1. Toolchain baseline

The scaffold uses these package baselines:

- Node.js 22.12+ (Vite 8 supports Node.js 20.19+ or 22.12+).
- npm provided with Node.js.
- Rust stable toolchain.
- Go 1.27.4 to compile the node agent when building desktop installers (not required on end-user computers).
- Tauri 2.13.x, React 19.3.x, Vite 8.4.x, and TypeScript 7.0.x.

Do not use prerelease Tauri 3 packages for this Tauri 2 application.

## 2. Pop!_OS / Ubuntu-based Linux prerequisites

The following package command follows the current Tauri prerequisites for Debian/Ubuntu-based systems:

    sudo apt update
    sudo apt install -y \
      libwebkit2gtk-4.1-dev \
      build-essential \
      curl \
      wget \
      file \
      libxdo-dev \
      libssl-dev \
      libayatana-appindicator3-dev \
      librsvg2-dev

Install the Rust stable toolchain using the official rustup instructions:

https://www.rust-lang.org/tools/install

Install Node.js LTS and Go 1.27.4 using their official download instructions (Go is only needed by developers/package builders):

- https://nodejs.org/en/download
- https://go.dev/dl/

Check the tools:

    node --version
    npm --version
    rustc --version
    cargo --version
    go version

## 3. Windows prerequisites

For a Windows desktop build, install:

- Node.js 22.12+ or a supported newer LTS release.
- Rust using the MSVC toolchain.
- Microsoft C++ Build Tools with Desktop development with C++ selected.
- Microsoft Edge WebView2 runtime (often already present on supported Windows 10/11 systems).
- Go 1.27.4.

Official instructions:

https://v2.tauri.app/start/prerequisites/

## 4. Install JavaScript workspace dependencies

Run from the repository root:

    npm install

## 5. Run the desktop UI in browser mode

This is useful for iterating on the React interface without compiling the native shell:

    npm run web:dev

Vite binds to loopback at:

http://127.0.0.1:1420

Browser mode is for UI development only. It does not provide the native Tauri host or connect to the Go node agent.

## 6. Run the Tauri desktop application

From the repository root:

    npm run dev:desktop

The Tauri CLI runs the configured Vite development server and opens the native desktop window.

## 7. Build the desktop installer

From the repository root:

    npm run build:desktop:linux     # Linux .deb, includes the Go node agent
    npm run build:desktop:windows   # Windows .msi, includes the Go node agent

The Tauri bundle hook builds a native node-agent binary for the selected target and embeds it in the installer. Go is therefore a build-time prerequisite, not an end-user installation requirement. A successful frontend build alone is not a successful native installer build.

## 8. Test and run the Go inventory probe

From the repository root:

    cd services/node-agent
    go mod tidy
    go test ./...
    go run ./cmd/homecluster-agent inventory
    go run ./cmd/homecluster-agent version

The initial collector intentionally reports only host facts it can read reliably through the standard library. RAM, GPU, disk, network interface, temperature, and battery collection are future platform-specific work.

## 9. Important development notes

- Never put private keys, passwords, pairing tokens, or local host secrets in Git.
- Do not add a generic remote command endpoint.
- Do not expose every filesystem path by default.
- Do not display placeholder metrics as real hardware data.
- Keep desktop UI and node-agent lifecycles separate.
- Test changes on physical Linux and Windows devices before marking a feature supported.
