import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import test from "node:test";
import { history } from "./history.mjs";

test("empty and mixed history reject warm previews, reordered rows and payload changes", context => {
  const group = mkdtempSync(join(tmpdir(), "home-fixture-"));
  context.after(() => rmSync(group, { recursive: true }));
  const dir = join(group, "Library/Application Support/unic-v2");
  mkdirSync(dir, { recursive: true });
  const database = new DatabaseSync(join(dir, "unic.db"));
  context.after(() => database.close());
  database.exec(`
    CREATE TABLE clip_items(seq INTEGER PRIMARY KEY,id,revision,kind,origin_kind,created_ms,
      updated_ms,last_seen_ms,total_bytes,content_key,expires_ms DEFAULT 0,last_used_ms DEFAULT 0);
    CREATE TABLE clip_item_parts(item_seq,ord,kind,mime,size,inline);
    CREATE TABLE clip_item_order(item_seq,order_ms);
    CREATE TABLE history_state(revision);
    INSERT INTO history_state VALUES (0);
  `);
  assert.equal(history(group, "D1", true).texts, 0);
  const previews = join(group, "Library/Caches/unic-cache/previews");
  mkdirSync(previews, { recursive: true });
  const thumbnail = join(previews, "bench-497.png");
  writeFileSync(thumbnail, "stale");
  assert.throws(() => history(group, "D2", true), /warm previews/);
  rmSync(thumbnail);
  const receipt = history(group, "D2", true);
  assert.deepEqual(receipt, { dataset: "D2", texts: 400, images: 100, newest: "bench-499",
    sha256: "e223d5dc69c96d46cb991fee468ef6357ebee9b0975b9f16420a750cfbe5315c" });
  assert.deepEqual(history(group, "D2", false), receipt);
  assert.throws(() => history(group, "D1", false), /history mismatch/);
  assert.throws(() => history(group, "D2", true), /nonempty/);
  database.exec("UPDATE clip_item_order SET order_ms=0 WHERE item_seq=1");
  assert.throws(() => history(group, "D2", false), /history mismatch/);
  database.exec(`UPDATE clip_item_order SET order_ms=1798761600000 WHERE item_seq=1;
    UPDATE clip_item_parts SET inline=zeroblob(size) WHERE item_seq=3`);
  assert.throws(() => history(group, "D2", false), /history mismatch/);
});
