import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { lstatSync, readFileSync, readlinkSync } from "node:fs";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";

export const repo = resolve(import.meta.dirname, "../..");
const digest = data => createHash("sha256").update(data).digest("hex");

export function sourceIdentity() {
  const git = (...args) => execFileSync("git", args, {
    cwd: repo, encoding: "utf8", maxBuffer: 16 * 1024 * 1024,
  });
  const commit = git("rev-parse", "HEAD").trim();
  const files = new Set([
    ...git("diff", "--name-only", "--no-renames", "-z", commit, "--").split("\0"),
    ...git("ls-files", "--others", "--exclude-standard", "-z").split("\0"),
  ]);
  files.delete("");
  const changes = [...files].sort().map(file => {
    const path = resolve(repo, file);
    const stat = lstatSync(path, { throwIfNoEntry: false });
    if (!stat) return [file, "deleted"];
    if (stat.isSymbolicLink()) return [file, "symlink", digest(readlinkSync(path, { encoding: "buffer" }))];
    if (!stat.isFile()) throw new Error("Unsupported source entry");
    return [file, stat.mode & 0o111, digest(readFileSync(path))];
  });
  return { commit, worktreeSha256: changes.length ? digest(JSON.stringify(changes)) : null };
}

export function readBuildSource(path) {
  const { commit, worktreeSha256 } = JSON.parse(readFileSync(path, "utf8"));
  if (typeof commit !== "string" || !/^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(commit) ||
      !(worktreeSha256 === null || (typeof worktreeSha256 === "string" && /^[0-9a-f]{64}$/.test(worktreeSha256)))) {
    throw new Error("Invalid build source receipt");
  }
  return { commit, worktreeSha256 };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  console.log(JSON.stringify(sourceIdentity()));
}
