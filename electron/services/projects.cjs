const fs = require("node:fs/promises");
const path = require("node:path");

async function ensureProjectFolders(root) {
  for (const folder of ["scripts", "scenes", "circuits", "runs", "data", "reports"]) {
    await fs.mkdir(path.join(root, folder), { recursive: true });
  }
}

module.exports = { ensureProjectFolders };
