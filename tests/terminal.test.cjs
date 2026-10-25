const assert = require("node:assert/strict");
const { test } = require("node:test");
const { createTerminalService } = require("../electron/services/terminal.cjs");

function createFakePty() {
  const spawned = [];
  return {
    spawned,
    spawn(shell, args, options) {
      const dataListeners = new Set();
      const exitListeners = new Set();
      const terminal = {
        shell,
        args,
        options,
        writes: [],
        resizes: [],
        killed: false,
        write(data) { this.writes.push(data); },
        resize(cols, rows) { this.resizes.push({ cols, rows }); },
        kill() { this.killed = true; },
        onData(listener) {
          dataListeners.add(listener);
          return { dispose: () => dataListeners.delete(listener) };
        },
        onExit(listener) {
          exitListeners.add(listener);
          return { dispose: () => exitListeners.delete(listener) };
        },
        emitData(data) { for (const listener of dataListeners) listener(data); },
        emitExit(details) { for (const listener of exitListeners) listener(details); },
        captureDataListener() { return dataListeners.values().next().value; },
      };
      spawned.push(terminal);
      return terminal;
    },
  };
}

test("terminal starts lazily in the project, forwards interactive I/O, resizes, and stops", () => {
  const fakePty = createFakePty();
  let projectRoot = "/workspace/first-project";
  const sent = [];
  const service = createTerminalService({
    pty: fakePty,
    getProjectRoot: () => projectRoot,
    getMainWindow: () => ({ webContents: { send: (channel, payload) => sent.push({ channel, payload }) } }),
  });

  assert.equal(fakePty.spawned.length, 0, "constructing the service does not launch a shell");
  const started = service.start({ cols: 101, rows: 31 });
  assert.deepEqual(started, { running: true, cwd: projectRoot });
  assert.equal(fakePty.spawned.length, 1);
  assert.equal(fakePty.spawned[0].options.cwd, projectRoot);
  assert.equal(fakePty.spawned[0].options.cols, 101);
  assert.equal(fakePty.spawned[0].options.rows, 31);
  assert.deepEqual(service.start({ cols: 80, rows: 24 }), { running: true, cwd: projectRoot });
  assert.equal(fakePty.spawned.length, 1, "repeated start reuses the same shell process");

  service.write("cd /tmp\r");
  service.write("printf ready\r");
  service.write("\u0003");
  assert.deepEqual(fakePty.spawned[0].writes, ["cd /tmp\r", "printf ready\r", "\u0003"]);

  assert.equal(service.resize({ cols: 132, rows: 40 }), true);
  assert.deepEqual(fakePty.spawned[0].resizes, [{ cols: 132, rows: 40 }]);
  fakePty.spawned[0].emitData("ready\r\n");
  assert.deepEqual(sent, [{ channel: "crimson:terminal-output", payload: "ready\r\n" }]);

  assert.equal(service.stop(), true);
  assert.equal(fakePty.spawned[0].killed, true);
  assert.equal(service.resize({ cols: 90, rows: 20 }), false);
  fakePty.spawned[0].emitData("stale output");
  assert.equal(sent.length, 2, "stopped PTY output is no longer forwarded");
  assert.deepEqual(sent[1], { channel: "crimson:terminal-exit", payload: { exitCode: null, signal: null } });
  assert.throws(() => service.write("no session"), /Terminal is not running/);
});

test("project restart stops the old shell and exits are reported", () => {
  const fakePty = createFakePty();
  let projectRoot = "/workspace/old";
  const sent = [];
  const service = createTerminalService({
    pty: fakePty,
    getProjectRoot: () => projectRoot,
    getMainWindow: () => ({ webContents: { send: (channel, payload) => sent.push({ channel, payload }) } }),
  });

  service.start();
  const oldTerminal = fakePty.spawned[0];
  const lateOutput = oldTerminal.captureDataListener();
  service.restart();
  assert.equal(oldTerminal.killed, true);
  projectRoot = "/workspace/new";
  service.start();
  assert.equal(fakePty.spawned[1].options.cwd, "/workspace/new");
  lateOutput("late output from replaced PTY");
  assert.equal(sent.some(event => event.channel === "crimson:terminal-output"), false,
    "an already-queued event from a replaced PTY is ignored");

  fakePty.spawned[1].emitExit({ exitCode: 7, signal: 0 });
  assert.deepEqual(sent.at(-1), {
    channel: "crimson:terminal-exit",
    payload: { exitCode: 7, signal: 0 },
  });
  assert.equal(service.resize({ cols: 80, rows: 24 }), false, "an exited shell is no longer active");
});
