const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const { PassThrough, Writable } = require("node:stream");
const { test } = require("node:test");
const {
  createErrorLogger,
  isNativeStderrLine,
  resolveErrorLogDirectory,
} = require("../electron/services/error-logger.cjs");
const { buildElectronArgs, teeNativeStderr } = require("../electron/launch.cjs");
const { wrapIpcHandler } = require("../electron/register-ipc.cjs");

async function withLogDirectory(callback) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-error-logger-"));
  try {
    await callback(path.join(root, "logs"));
  } finally {
    await fs.rm(root, { recursive: true, force: true });
  }
}

test("writes structured JSONL errors and redacts likely secrets", async () => {
  await withLogDirectory(async logDirectory => {
    const logger = createErrorLogger({ logDirectory });
    await logger.initialize();
    await logger.error(new Error("authorization: Bearer abc123 token=secret-value"), {
      source: "test",
      channel: "crimson:test",
    });

    const [line] = (await fs.readFile(path.join(logDirectory, "errors.jsonl"), "utf8")).trim().split("\n");
    const record = JSON.parse(line);
    assert.equal(record.level, "error");
    assert.equal(record.source, "test");
    assert.equal(record.channel, "crimson:test");
    assert.match(record.timestamp, /^\d{4}-\d\d-\d\dT/);
    assert.match(record.message, /\[REDACTED\]/);
    assert.doesNotMatch(line, /abc123|secret-value/);
    assert.match(record.stack, /Error: authorization:/);
  });
});

test("initializes the central log directory before the first error", async () => {
  await withLogDirectory(async logDirectory => {
    const logger = createErrorLogger({ logDirectory });
    await logger.initialize();
    assert.deepEqual(await fs.readdir(logDirectory), []);
  });
});

test("shared error-log directory follows CRIMSON_ERROR_LOG_DIR before userData fallback", () => {
  assert.equal(resolveErrorLogDirectory({
    env: { CRIMSON_ERROR_LOG_DIR: "/tmp/crimson-central" },
    userDataPath: "/user/data",
  }), "/tmp/crimson-central");
  assert.equal(resolveErrorLogDirectory({
    env: {},
    userDataPath: "/user/data",
  }), path.join("/user/data", "logs"));
});

test("unsafe SwiftShader is restricted to root development launches", () => {
  assert.ok(buildElectronArgs({ uid: 0, dev: true }).includes("--enable-unsafe-swiftshader"));
  assert.ok(!buildElectronArgs({ uid: 0, dev: false }).includes("--enable-unsafe-swiftshader"));
  assert.ok(!buildElectronArgs({ uid: 1000, dev: true }).includes("--enable-unsafe-swiftshader"));
});

test("native Chromium stderr is teed and recorded in central JSONL without renderer payloads", async () => {
  await withLogDirectory(async logDirectory => {
    const logger = createErrorLogger({ logDirectory });
    await logger.initialize();
    const stderr = new PassThrough();
    const outputChunks = [];
    const output = new Writable({ write(chunk, _encoding, callback) { outputChunks.push(Buffer.from(chunk)); callback(); } });
    const input = [
      "[5767:1024/233858.878516:ERROR:bus.cc(407)] Failed to connect to the bus",
      "[41:1024/123456.789:WARNING:gpu/command_buffer/service.cc:7] software WebGL fallback",
      "GPU stall due to ReadPixels token=private-token",
      "[crimson] renderer payload: private source",
      "Traceback (most recent call last): print('private source')",
    ].join("\n") + "\n";
    const ended = new Promise(resolve => stderr.once("end", resolve));
    teeNativeStderr(stderr, { output, logger });
    stderr.write(input.slice(0, 79));
    stderr.end(input.slice(79));
    await ended;
    await logger.flush();

    assert.equal(Buffer.concat(outputChunks).toString("utf8"), input);
    assert.equal(isNativeStderrLine("[crimson] renderer payload: private source"), false);
    const records = (await fs.readFile(path.join(logDirectory, "errors.jsonl"), "utf8"))
      .trim().split("\n").map(line => JSON.parse(line));
    assert.equal(records.length, 3);
    assert.equal(records[0].name, "NativeStderr");
    assert.equal(records[0].source, "electron-native-stderr");
    assert.equal(records[0].event, "stderr");
    assert.match(records[0].message, /Failed to connect to the bus/);
    assert.equal(records[0].level, "error");
    assert.match(records[1].message, /software WebGL/);
    assert.match(records[2].message, /GPU stall due to ReadPixels/);
    assert.match(records[2].message, /\[REDACTED\]/);
    assert.doesNotMatch(JSON.stringify(records), /private-token|private source|Traceback/);
  });
});

test("appends errors and rotates oversized JSONL files", async () => {
  await withLogDirectory(async logDirectory => {
    const logger = createErrorLogger({ logDirectory, maxBytes: 400, maxFiles: 2 });
    for (let index = 0; index < 8; index += 1) {
      await logger.error(`failure-${index}-${"x".repeat(90)}`, { source: "rotation-test" });
    }
    await logger.flush();

    const entries = await fs.readdir(logDirectory);
    assert.deepEqual(entries.sort(), ["errors.jsonl", "errors.jsonl.1", "errors.jsonl.2"]);
    for (const name of entries) {
      const content = await fs.readFile(path.join(logDirectory, name), "utf8");
      assert.ok(Buffer.byteLength(content) <= 400);
      for (const line of content.trim().split("\n")) assert.equal(typeof JSON.parse(line).timestamp, "string");
    }
    assert.match(await fs.readFile(path.join(logDirectory, "errors.jsonl"), "utf8"), /failure-7/);
  });
});

test("IPC wrapper logs rejection context without recording arguments and preserves rejection", async () => {
  await withLogDirectory(async logDirectory => {
    const logger = createErrorLogger({ logDirectory });
    const wrapped = wrapIpcHandler("crimson:terminal-input", async () => {
      throw new Error("password=hunter2 rejected");
    }, logger);

    await assert.rejects(wrapped({}, "secret keystrokes"), /password=hunter2/);
    await logger.flush();
    const content = await fs.readFile(path.join(logDirectory, "errors.jsonl"), "utf8");
    assert.match(content, /crimson:terminal-input/);
    assert.match(content, /\[REDACTED\]/);
    assert.doesNotMatch(content, /secret keystrokes|hunter2/);
  });
});

test("Python result failures are logged without traceback source", async () => {
  await withLogDirectory(async logDirectory => {
    const logger = createErrorLogger({ logDirectory });
    const wrapped = wrapIpcHandler("crimson:python", async () => ({
      stdout: "",
      error: "Traceback (most recent call last):\n  File \"cell\", line 1\n    print('private source')\nValueError: invalid cell",
    }), logger);

    await wrapped({}, "print('private source')");
    await logger.flush();
    const content = await fs.readFile(path.join(logDirectory, "errors.jsonl"), "utf8");
    assert.match(content, /ValueError/);
    assert.doesNotMatch(content, /private source|Traceback/);
  });
});
