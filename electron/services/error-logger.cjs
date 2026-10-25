const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");

const MAX_MESSAGE_LENGTH = 2_000;
const MAX_STACK_LENGTH = 8_000;
const SECRET_PATTERNS = [
  /(\bauthorization\b\s*[:=]\s*)(?:bearer\s+)?[^\s,;"']+/gi,
  /\bbearer\s+[a-z0-9._~+/=-]+/gi,
  /((?:api[_-]?key|token|password|passwd|secret)\b\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;"'}]+)/gi,
];

const CHROMIUM_NATIVE_LOG = /^\[\d+:\d+\/[\d:.]+:(?:ERROR|WARNING|INFO|VERBOSE):[^\]]+\]/i;
const KNOWN_WEBGL_DIAGNOSTICS = /(?:software WebGL.{0,120}deprecated|GPU stall due to ReadPixels|unsafe SwiftShader)/i;

function resolveErrorLogDirectory({
  env = process.env,
  userDataPath,
  appName = "crimson-workbench",
  platform = process.platform,
  home = os.homedir(),
} = {}) {
  if (typeof env.CRIMSON_ERROR_LOG_DIR === "string" && env.CRIMSON_ERROR_LOG_DIR.trim()) {
    return path.resolve(env.CRIMSON_ERROR_LOG_DIR);
  }

  let appDataPath;
  if (platform === "win32") appDataPath = env.APPDATA || path.join(home, "AppData", "Roaming");
  else if (platform === "darwin") appDataPath = path.join(home, "Library", "Application Support");
  else appDataPath = env.XDG_CONFIG_HOME || path.join(home, ".config");

  return path.join(userDataPath || path.join(appDataPath, appName), "logs");
}

function isNativeStderrLine(line) {
  return CHROMIUM_NATIVE_LOG.test(line) || KNOWN_WEBGL_DIAGNOSTICS.test(line);
}

function recordNativeStderrLine(logger, line) {
  if (!isNativeStderrLine(line)) return false;
  void logger.nativeStderr(line, { source: "electron-native-stderr", event: "stderr" });
  return true;
}

function sanitizeText(value, maxLength = MAX_MESSAGE_LENGTH) {
  let text;
  try {
    text = typeof value === "string" ? value : String(value);
  } catch {
    text = "[unprintable error]";
  }
  for (const pattern of SECRET_PATTERNS) {
    text = text.replace(pattern, (_match, prefix) => `${prefix || ""}[REDACTED]`);
  }
  return text.slice(0, maxLength);
}

function describeError(error) {
  if (error instanceof Error) {
    return {
      name: sanitizeText(error.name || "Error", 120),
      message: sanitizeText(error.message || error.name || "Error"),
      stack: error.stack ? sanitizeText(error.stack, MAX_STACK_LENGTH) : undefined,
    };
  }
  if (typeof error === "string") {
    return { name: "Error", message: sanitizeText(error) };
  }
  if (error && typeof error === "object") {
    let name;
    let message;
    let stack;
    try {
      if (typeof error.name === "string") name = error.name;
      if (typeof error.message === "string") message = error.message;
      if (typeof error.stack === "string") stack = error.stack;
    } catch {
      // A hostile object should not make error reporting itself fail.
    }
    return {
      name: sanitizeText(name || "Error", 120),
      message: sanitizeText(message || "Unknown error"),
      ...(stack ? { stack: sanitizeText(stack, MAX_STACK_LENGTH) } : {}),
    };
  }
  return { name: "Error", message: sanitizeText(error === undefined ? "Unknown error" : error) };
}

function createErrorLogger({ logDirectory, maxBytes = 5 * 1024 * 1024, maxFiles = 3 } = {}) {
  let pendingWrites = Promise.resolve();

  function enqueueRecord(record) {
    const write = pendingWrites.then(() => appendRecord(record));
    pendingWrites = write.catch(() => {});
    return pendingWrites;
  }

  function addContext(record, context) {
    if (context && typeof context === "object") {
      for (const key of ["source", "channel", "event"]) {
        try {
          if (typeof context[key] === "string") record[key] = sanitizeText(context[key], 160);
        } catch {
          // Ignore malformed context fields.
        }
      }
    }
    return record;
  }

  async function rotateIfNeeded(filePath, incomingBytes) {
    let size = 0;
    try {
      size = (await fs.stat(filePath)).size;
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
    if (size === 0 || size + incomingBytes <= maxBytes) return;

    await fs.rm(`${filePath}.${maxFiles}`, { force: true });
    for (let index = maxFiles - 1; index >= 1; index -= 1) {
      try {
        await fs.rename(`${filePath}.${index}`, `${filePath}.${index + 1}`);
      } catch (error) {
        if (error.code !== "ENOENT") throw error;
      }
    }
    try {
      await fs.rename(filePath, `${filePath}.1`);
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
  }

  async function appendRecord(record) {
    if (!logDirectory) return;
    try {
      const filePath = path.join(logDirectory, "errors.jsonl");
      const line = `${JSON.stringify(record)}\n`;
      await fs.mkdir(logDirectory, { recursive: true });
      await rotateIfNeeded(filePath, Buffer.byteLength(line));
      await fs.appendFile(filePath, line, { encoding: "utf8" });
    } catch (error) {
      // Logging is best-effort and must never crash the application.
      try {
        console.error(`[crimson] Could not persist error log: ${sanitizeText(error?.message || error, 500)}`);
      } catch {
        // No further recovery is possible if the console itself is unavailable.
      }
    }
  }

  function error(error, context = {}) {
    const record = addContext({
      timestamp: new Date().toISOString(),
      level: "error",
      ...describeError(error),
    }, context);
    return enqueueRecord(record);
  }

  function warning(message, context = {}) {
    const record = addContext({
      timestamp: new Date().toISOString(),
      level: "warning",
      name: "NativeStderr",
      message: sanitizeText(message),
    }, context);
    return enqueueRecord(record);
  }

  function nativeStderr(message, context = {}) {
    const record = addContext({
      timestamp: new Date().toISOString(),
      level: /:\s*ERROR:/i.test(String(message)) ? "error" : "warning",
      name: "NativeStderr",
      message: sanitizeText(message),
    }, context);
    return enqueueRecord(record);
  }

  function initialize() {
    const write = pendingWrites.then(async () => {
      if (!logDirectory) return;
      try {
        await fs.mkdir(logDirectory, { recursive: true });
      } catch (error) {
        try {
          console.error(`[crimson] Could not create error log directory: ${sanitizeText(error?.message || error, 500)}`);
        } catch {
          // Best effort only.
        }
      }
    });
    pendingWrites = write.catch(() => {});
    return pendingWrites;
  }

  return {
    error,
    warning,
    nativeStderr,
    initialize,
    flush: () => pendingWrites,
  };
}

module.exports = {
  createErrorLogger,
  describeError,
  isNativeStderrLine,
  recordNativeStderrLine,
  resolveErrorLogDirectory,
  sanitizeText,
};
