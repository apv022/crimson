const { spawn } = require("node:child_process");
const { StringDecoder } = require("node:string_decoder");
const electron = require("electron");
const packageInfo = require("../package.json");
const {
  createErrorLogger,
  recordNativeStderrLine,
  resolveErrorLogDirectory,
} = require("./services/error-logger.cjs");

const MAX_NATIVE_LINE_LENGTH = 2_000;

function buildElectronArgs({ dev = false, uid = process.getuid?.() } = {}) {
  const args = ["--ozone-platform=x11"];
  if (uid === 0) args.push("--no-sandbox", "--disable-gpu");
  if (uid === 0 && dev) {
    // Root-container development cannot use the normal GPU path. SwiftShader is
    // an explicitly lower-security, development-only software WebGL fallback.
    args.push("--enable-unsafe-swiftshader");
  }
  args.push(".");
  return args;
}

function teeNativeStderr(stderr, { output = process.stderr, logger } = {}) {
  const decoder = new StringDecoder("utf8");
  let pending = "";

  function recordLine(line) {
    recordNativeStderrLine(logger, line.slice(0, MAX_NATIVE_LINE_LENGTH));
  }

  function consume(text) {
    pending += text;
    let newline;
    while ((newline = pending.indexOf("\n")) !== -1) {
      recordLine(pending.slice(0, newline).replace(/\r$/, ""));
      pending = pending.slice(newline + 1);
    }
    if (pending.length > MAX_NATIVE_LINE_LENGTH) pending = pending.slice(0, MAX_NATIVE_LINE_LENGTH);
  }

  stderr.on("data", chunk => {
    output.write(chunk);
    consume(decoder.write(chunk));
  });
  stderr.on("end", () => {
    consume(decoder.end());
    if (pending) recordLine(pending.replace(/\r$/, ""));
    pending = "";
  });
}

function launch() {
  const dev = process.argv.includes("--dev");
  const logDirectory = resolveErrorLogDirectory({ appName: packageInfo.name });
  const errorLogger = createErrorLogger({ logDirectory });
  void errorLogger.initialize();

  const child = spawn(electron, buildElectronArgs({ dev }), {
    stdio: ["inherit", "inherit", "pipe"],
    env: {
      ...process.env,
      CRIMSON_ERROR_LOG_DIR: logDirectory,
      ...(dev ? { VITE_DEV_SERVER_URL: "http://127.0.0.1:5173" } : {}),
    },
  });
  teeNativeStderr(child.stderr, { logger: errorLogger });
  child.on("error", error => {
    process.stderr.write(`[crimson] Could not launch Electron: ${error.message}\n`);
  });
  child.on("close", code => {
    void errorLogger.flush().finally(() => process.exit(code ?? 1));
  });
}

if (require.main === module) launch();

module.exports = { buildElectronArgs, launch, teeNativeStderr };
