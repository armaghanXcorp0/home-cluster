import { chmodSync, mkdirSync, rmSync } from "node:fs";
import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

const scriptDirectory = path.dirname(fileURLToPath(import.meta.url));
const repositoryRoot = path.resolve(scriptDirectory, "..");
const agentDirectory = path.join(repositoryRoot, "services", "node-agent");
const binaryDirectory = path.join(repositoryRoot, "apps", "desktop", "src-tauri", "binaries");

const triple = process.env.TAURI_ENV_TARGET_TRIPLE ?? "";
const targetArch = triple.split("-")[0] ?? "";
const platform = (process.env.TAURI_ENV_PLATFORM ?? process.platform).toLowerCase();

const goos = triple.includes("windows")
  ? "windows"
  : triple.includes("linux")
    ? "linux"
    : triple.includes("apple-darwin") || platform === "darwin"
      ? "darwin"
      : platform === "windows" || platform === "win32"
        ? "windows"
        : platform === "linux"
          ? "linux"
          : null;

const archValue = targetArch || process.env.TAURI_ENV_ARCH || process.arch;
const archMap = {
  x86_64: "amd64",
  amd64: "amd64",
  x64: "amd64",
  aarch64: "arm64",
  arm64: "arm64",
  i686: "386",
  x86: "386",
  armv7: "arm",
};

const goarch = archMap[String(archValue).toLowerCase()];
if (!goos || !goarch) {
  console.error(
    `Unsupported HomeCluster agent target. Tauri target: "${triple || "host"}"; platform: "${platform}"; architecture: "${archValue}".`,
  );
  process.exit(1);
}

mkdirSync(binaryDirectory, { recursive: true });
for (const staleName of ["homecluster-agent", "homecluster-agent.exe"]) {
  rmSync(path.join(binaryDirectory, staleName), { force: true });
}

const extension = goos === "windows" ? ".exe" : "";
const outputPath = path.join(binaryDirectory, `homecluster-agent${extension}`);
const environment = {
  ...process.env,
  GOOS: goos,
  GOARCH: goarch,
  CGO_ENABLED: "0",
};

// Installer jobs run independently from the Go test job. Resolve module checksums
// here as well so the packaging runner does not rely on a go.sum created elsewhere.
const tidyEnvironment = { ...process.env };
delete tidyEnvironment.GOOS;
delete tidyEnvironment.GOARCH;
delete tidyEnvironment.CGO_ENABLED;

console.log("Resolving HomeCluster agent module dependencies...");
const tidy = spawnSync("go", ["mod", "tidy"], {
  cwd: agentDirectory,
  env: tidyEnvironment,
  stdio: "inherit",
});
if (tidy.error) {
  console.error(`Could not start Go module dependency resolution: ${tidy.error.message}`);
  process.exit(1);
}
if (tidy.status !== 0) {
  process.exit(tidy.status ?? 1);
}

console.log(`Building HomeCluster agent for ${goos}/${goarch}...`);
const result = spawnSync(
  "go",
  [
    "build",
    "-trimpath",
    "-buildvcs=false",
    "-ldflags=-s -w",
    "-o",
    outputPath,
    "./cmd/homecluster-agent",
  ],
  {
    cwd: agentDirectory,
    env: environment,
    stdio: "inherit",
  },
);

if (result.error) {
  console.error(`Could not start the Go compiler: ${result.error.message}`);
  console.error("Install Go 1.27.4 on the build computer and retry.");
  process.exit(1);
}
if (result.status !== 0) {
  process.exit(result.status ?? 1);
}

if (goos !== "windows") {
  chmodSync(outputPath, 0o755);
}
console.log(`Bundled agent build ready: ${outputPath}`);
