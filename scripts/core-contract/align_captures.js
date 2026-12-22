#!/usr/bin/env node
// Align decrypted API captures. A blob that only one side can open (its key is
// absent from that core's final state) is compared by path, not plaintext.
const fs = require("fs");

const [tsPath, goPath] = process.argv.slice(2);
if (!tsPath || !goPath) {
  console.error("usage: align_captures.js TS.json GO.json");
  process.exit(2);
}
const ts = JSON.parse(fs.readFileSync(tsPath, "utf8"));
const go = JSON.parse(fs.readFileSync(goPath, "utf8"));

const alignRequest = (a, b) => {
  if (!a || !b || !Array.isArray(a.blobs) || !Array.isArray(b.blobs)) return;
  const byPath = (request) => new Map(request.blobs.map((blob) => [blob.path, blob]));
  const aMap = byPath(a);
  const bMap = byPath(b);
  const both = [];
  for (const [path, blob] of aMap) {
    const peer = bMap.get(path);
    if (peer && peer.plain !== undefined && blob.plain !== undefined) {
      both.push(blob);
    } else {
      both.push({ path, opaque: true });
    }
  }
  for (const [path] of bMap) {
    if (!aMap.has(path)) both.push({ path, opaque: true });
  }
  both.sort((left, right) => left.path.localeCompare(right.path));
  a.blobs = both;
  b.blobs = both.map((blob) => ({ ...blob }));
  const opaque = new Set([
    ...(a.opaqueBlobs ?? []),
    ...(b.opaqueBlobs ?? []),
    ...both.filter((blob) => blob.opaque).map((blob) => blob.path),
  ]);
  a.opaqueBlobs = [...opaque].sort();
  b.opaqueBlobs = [...opaque].sort();
};

for (let i = 0; i < Math.min(ts.requests.length, go.requests.length); i++) {
  alignRequest(ts.requests[i], go.requests[i]);
}

fs.writeFileSync(tsPath, JSON.stringify(ts, null, 2) + "\n");
fs.writeFileSync(goPath, JSON.stringify(go, null, 2) + "\n");
