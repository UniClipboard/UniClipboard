import { createHash } from "node:crypto";
import { existsSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { crc32, deflateSync } from "node:zlib";
import { DatabaseSync } from "node:sqlite";

function word(value) {
  const bytes = Buffer.alloc(4);
  bytes.writeUInt32BE(value);
  return bytes;
}

function chunk(type, data) {
  const body = Buffer.concat([Buffer.from(type), data]);
  return Buffer.concat([word(data.length), body, word(crc32(body))]);
}

function image(index) {
  const row = Buffer.alloc(1 + 128 * 3);
  for (let pixel = 0; pixel < 128; pixel++) {
    row.set([index, pixel, 255 - index], 1 + pixel * 3);
  }
  return Buffer.concat([
    Buffer.from("89504e470d0a1a0a", "hex"),
    chunk("IHDR", Buffer.concat([word(128), word(128), Buffer.from([8, 2, 0, 0, 0])])),
    chunk("IDAT", deflateSync(Buffer.concat(Array(128).fill(row)))),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

function corpus(dataset) {
  if (!["D1", "D2"].includes(dataset)) throw new Error("unknown history dataset");
  return Array.from({ length: dataset === "D1" ? 0 : 500 }, (_, index) => {
    const id = `bench-${String(index).padStart(3, "0")}`;
    const picture = index % 5 === 2;
    const body = picture ? image(Math.floor(index / 5)) : Buffer.from(`Synthetic ${id}`);
    return [id, picture ? "image" : "text", 1798761600000 + index * 1000,
      picture ? "image/png" : "text/plain", body];
  });
}

function digest(rows) {
  const hash = createHash("sha256");
  for (const [id, kind, time, mime, bytes] of rows) {
    hash.update(JSON.stringify([id, kind, time, mime, bytes.length])).update(bytes);
  }
  return hash.digest("hex");
}

export function history(group, dataset, seed) {
  return historyDatabase(join(group, "Library/Application Support/unic-v2/unic.db"),
    join(group, "Library/Caches/unic-cache/previews"), dataset, seed);
}

export function historyDatabase(path, previews, dataset, seed) {
  const rows = corpus(dataset);
  if (seed && existsSync(previews) && readdirSync(previews).length) throw new Error("warm previews");
  const database = new DatabaseSync(path, { readOnly: !seed });
  try {
    database.exec(seed ? "BEGIN IMMEDIATE" : "BEGIN");
    const count = table => database.prepare(`SELECT count(*) AS n FROM ${table}`).get().n;
    if (seed) {
      if (count("clip_items")) throw new Error("nonempty profile");
      const insert = database.prepare(`INSERT INTO clip_items
        (id,revision,kind,origin_kind,created_ms,updated_ms,last_seen_ms,total_bytes,content_key)
        VALUES (?,1,?,'local_system',?,?,?,?,X'')`);
      const part = database.prepare(`INSERT INTO clip_item_parts(item_seq,ord,kind,mime,size,inline)
        VALUES (?,0,'rep',?,?,?)`);
      const order = database.prepare("INSERT INTO clip_item_order(item_seq,order_ms) VALUES (?,?)");
      for (const [id, kind, time, mime, bytes] of rows) {
        const { lastInsertRowid } = insert.run(id, kind, time, time, time, bytes.length);
        part.run(lastInsertRowid, mime, bytes.length, bytes);
        order.run(lastInsertRowid, time);
      }
      database.exec(`UPDATE history_state SET revision=revision+${rows.length}`);
    }
    const actual = database.prepare(`SELECT id,items.kind,created_ms,mime,inline
      FROM clip_items items JOIN clip_item_order ordering ON ordering.item_seq=items.seq
      JOIN clip_item_parts parts ON parts.item_seq=items.seq
      WHERE ord=0 AND parts.kind='rep' AND size=length(inline) AND total_bytes=size
        AND expires_ms=0 AND order_ms=created_ms AND last_seen_ms=created_ms AND last_used_ms=0
      ORDER BY order_ms DESC,items.seq DESC`).all();
    const manifest = digest(actual.map(row => [row.id, row.kind, row.created_ms, row.mime, row.inline]));
    if (count("clip_items") !== rows.length || count("clip_item_parts") !== rows.length ||
        actual.length !== rows.length || manifest !== digest(rows.reverse())) throw new Error("history mismatch");
    database.exec("COMMIT");
    return { dataset, sha256: manifest, texts: actual.filter(row => row.kind === "text").length,
      images: actual.filter(row => row.kind === "image").length, newest: actual[0]?.id ?? null };
  } finally {
    database.close();
  }
}
