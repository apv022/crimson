const fs = require("node:fs/promises");
const path = require("node:path");

const MAX_TEXT_BYTES = 2 * 1024 * 1024;

function isInside(root, candidate) {
  const relative = path.relative(root, candidate);
  return relative === "" || (!relative.startsWith(`..${path.sep}`) && relative !== ".." && !path.isAbsolute(relative));
}

function validateRelativePath(relativePath, allowEmpty = false) {
  if (typeof relativePath !== "string") throw new TypeError("Project path must be a string");
  if (relativePath.includes("\0") || path.isAbsolute(relativePath) || /^[a-zA-Z]:/.test(relativePath) || relativePath.startsWith("\\")) {
    throw new Error("Project path must be relative");
  }
  const segments = relativePath.replace(/\\/g, "/").split("/");
  if ((!allowEmpty && relativePath.length === 0) || segments.some(segment => segment === "..")) {
    throw new Error("Invalid project path");
  }
  return segments.filter(segment => segment && segment !== ".").join(path.sep);
}

function createProjectFilesService({ getProjectRoot }) {
  async function resolveProjectRoot() {
    const root = await fs.realpath(getProjectRoot());
    const stats = await fs.stat(root);
    if (!stats.isDirectory()) throw new Error("Project root is not a directory");
    return root;
  }

  async function resolveSafePath(relativePath, { allowEmpty = false, kind } = {}) {
    const root = await resolveProjectRoot();
    const normalized = validateRelativePath(relativePath, allowEmpty);
    const candidate = path.resolve(root, normalized);
    if (!isInside(root, candidate)) throw new Error("Project path is outside the project root");

    let current = root;
    const segments = normalized ? normalized.split(path.sep) : [];
    for (let index = 0; index < segments.length; index += 1) {
      current = path.join(current, segments[index]);
      let stats;
      try { stats = await fs.lstat(current); }
      catch (error) {
        if (error.code === "ENOENT" && kind === "write" && index < segments.length - 1) {
          try { await fs.mkdir(current); }
          catch (mkdirError) { if (mkdirError.code !== "EEXIST") throw mkdirError; }
          stats = await fs.lstat(current);
        } else if (error.code === "ENOENT" && kind === "write" && index === segments.length - 1) break;
        else throw error;
      }
      if (stats.isSymbolicLink()) throw new Error("Symbolic links are not supported in project paths");
      if (index < segments.length - 1 && !stats.isDirectory()) throw new Error("Project path contains a non-directory");
    }

    const checkPath = kind === "write" ? path.dirname(candidate) : candidate;
    const realCheckPath = await fs.realpath(checkPath);
    if (!isInside(root, realCheckPath)) throw new Error("Project path is outside the project root");
    if (kind === "write") {
      const parentStats = await fs.stat(realCheckPath);
      if (!parentStats.isDirectory()) throw new Error("Project file parent is not a directory");
    }
    return { root, candidate };
  }

  async function list(relativeDirectory = "") {
    let candidate;
    try { ({ candidate } = await resolveSafePath(relativeDirectory, { allowEmpty: true })); }
    catch (error) {
      if (error.code === "ENOENT") return [];
      throw error;
    }
    const stats = await fs.stat(candidate);
    if (!stats.isDirectory()) throw new Error("Project path is not a directory");
    const entries = await fs.readdir(candidate, { withFileTypes: true });
    return entries
      .filter(entry => !entry.isSymbolicLink() && (entry.isDirectory() || entry.isFile()))
      .map(entry => ({
        name: entry.name,
        relativePath: [relativeDirectory.replace(/\\/g, "/").replace(/\/$/, ""), entry.name].filter(Boolean).join("/"),
        kind: entry.isDirectory() ? "directory" : "file",
      }))
      .sort((a, b) => a.kind === b.kind ? a.name.localeCompare(b.name) : a.kind === "directory" ? -1 : 1);
  }

  async function readText(relativePath) {
    const { candidate } = await resolveSafePath(relativePath);
    const stats = await fs.stat(candidate);
    if (!stats.isFile()) throw new Error("Project path is not a file");
    if (stats.size > MAX_TEXT_BYTES) throw new Error(`Project file exceeds the ${MAX_TEXT_BYTES} byte read limit`);
    const contents = await fs.readFile(candidate);
    if (contents.length > MAX_TEXT_BYTES) throw new Error(`Project file exceeds the ${MAX_TEXT_BYTES} byte read limit`);
    try { return new TextDecoder("utf-8", { fatal: true }).decode(contents); }
    catch { throw new Error("Project file is not valid UTF-8 text"); }
  }

  async function writeText(relativePath, contents) {
    if (typeof contents !== "string") throw new TypeError("Project file contents must be a string");
    const buffer = Buffer.from(contents, "utf8");
    if (buffer.length > MAX_TEXT_BYTES) throw new Error(`Project file exceeds the ${MAX_TEXT_BYTES} byte write limit`);
    const { candidate } = await resolveSafePath(relativePath, { kind: "write" });
    try {
      const stats = await fs.lstat(candidate);
      if (stats.isSymbolicLink() || !stats.isFile()) throw new Error("Project path is not a regular file");
    } catch (error) {
      if (error.code !== "ENOENT") throw error;
    }
    await fs.writeFile(candidate, buffer, { flag: "w" });
  }

  return { list, readText, writeText };
}

module.exports = { createProjectFilesService, MAX_TEXT_BYTES };
