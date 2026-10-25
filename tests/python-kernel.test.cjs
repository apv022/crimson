const assert = require("node:assert/strict");
const { test, after } = require("node:test");
const { createPythonKernel } = require("../electron/services/python-kernel.cjs");

const kernel = createPythonKernel({
  getProjectRoot: () => process.cwd(),
  getMainWindow: () => null,
});

after(() => kernel.stop());

test("Python kernel retains its namespace and restarts cleanly", async () => {
  const first = await kernel.execute("crimson_test_value = 40\nprint('ready')");
  assert.equal(first.stdout, "ready\n");
  assert.equal(first.error, null);

  const second = await kernel.execute("crimson_test_value + 2");
  assert.equal(second.stdout, "42\n");

  const failedCell = await kernel.execute("raise ValueError('cell failed')");
  assert.match(failedCell.error, /ValueError: cell failed/);
  const afterCellError = await kernel.execute("crimson_test_value");
  assert.equal(afterCellError.stdout, "40\n");

  kernel.restart();
  const afterRestart = await kernel.execute("crimson_test_value");
  assert.match(afterRestart.error, /NameError/);
});

test("Python kernel starts a fresh process after an unexpected exit", async () => {
  const recoveryKernel = createPythonKernel({
    getProjectRoot: () => process.cwd(),
    getMainWindow: () => null,
  });

  try {
    await assert.rejects(recoveryKernel.execute("import os; os._exit(23)"), /Python kernel stopped/);
    const recovered = await recoveryKernel.execute("print('recovered')");
    assert.equal(recovered.stdout, "recovered\n");
    assert.equal(recovered.error, null);
  } finally {
    recoveryKernel.stop();
  }
});
