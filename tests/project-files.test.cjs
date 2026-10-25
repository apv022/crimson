const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { createProjectFilesService } = require("../electron/services/project-files.cjs");

test("project files handle missing folders and create nested parents on write", async () => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-project-files-"));
  const files = createProjectFilesService({ getProjectRoot: () => root });
  try {
    assert.deepEqual(await files.list("wireframe"), []);
    await files.writeText("wireframe/nested/name.json", '{"ok":true}');
    assert.equal(await files.readText("wireframe/nested/name.json"), '{"ok":true}');
    assert.deepEqual((await files.list("wireframe")).map(entry => entry.name), ["nested"]);
  } finally {
    await fs.rm(root, { recursive: true, force: true });
  }
});

test("project files continue to reject traversal and symlink escapes", async () => {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-project-files-"));
  const outside = await fs.mkdtemp(path.join(os.tmpdir(), "crimson-project-outside-"));
  const files = createProjectFilesService({ getProjectRoot: () => root });
  try {
    await assert.rejects(files.writeText("../escape.txt", "blocked"), /relative|invalid|outside/i);
    await fs.symlink(outside, path.join(root, "linked"), "dir");
    await assert.rejects(files.writeText("linked/escape.txt", "blocked"), /symbolic|outside/i);
    await assert.rejects(files.list("linked"), /symbolic|outside/i);
    await assert.rejects(fs.access(path.join(outside, "escape.txt")));
  } finally {
    await fs.rm(root, { recursive: true, force: true });
    await fs.rm(outside, { recursive: true, force: true });
  }
});
