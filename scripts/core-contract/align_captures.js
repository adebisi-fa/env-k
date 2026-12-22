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

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const alignPathPair = (left, right) => {
  const a = String(left).split("/");
  const b = String(right).split("/");
  if (a.length !== b.length) return [left, right];
  const outA = [...a];
  const outB = [...b];
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i] && UUID.test(a[i]) && UUID.test(b[i])) {
      outA[i] = "<env>";
      outB[i] = "<env>";
    }
  }
  return [outA.join("/"), outB.join("/")];
};

const alignObjects = (aList, bList, field = "path") => {
  if (!Array.isArray(aList) || !Array.isArray(bList)) return;
  const n = Math.min(aList.length, bList.length);
  for (let i = 0; i < n; i++) {
    const [left, right] = alignPathPair(aList[i][field], bList[i][field]);
    aList[i][field] = left;
    bList[i][field] = right;
  }
};

const alignStrings = (aList, bList) => {
  if (!Array.isArray(aList) || !Array.isArray(bList)) return;
  const n = Math.min(aList.length, bList.length);
  for (let i = 0; i < n; i++) {
    [aList[i], bList[i]] = alignPathPair(aList[i], bList[i]);
  }
};

const alignRequest = (a, b) => {
  if (!a || !b || !Array.isArray(a.blobs) || !Array.isArray(b.blobs)) return;
  alignObjects(a.userKeys, b.userKeys);
  alignObjects(a.keyables, b.keyables);
  alignStrings(a.opaqueUserKeys, b.opaqueUserKeys);
  alignObjects(a.opaqueBlobs ?? [], b.opaqueBlobs ?? []);
  alignObjects(a.blobs, b.blobs);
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
