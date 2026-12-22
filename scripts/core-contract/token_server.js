#!/usr/bin/env node
// Harness-only: return the emailed device-grant token for an identity hash.
const http = require("http");
const mysql = require("mysql2/promise");

const PORT = Number(process.env.CORE_CONTRACT_TOKEN_PORT ?? 19200);

http
  .createServer(async (req, res) => {
    const url = new URL(req.url, "http://localhost");
    if (req.method !== "GET" || url.pathname !== "/device-token") {
      res.writeHead(404).end();
      return;
    }
    const identityHash = url.searchParams.get("identityHash") ?? "";
    try {
      const conn = await mysql.createConnection({
        host: "127.0.0.1", port: 3309, user: "root",
        database: "envkey_development_community",
      });
      const [rows] = await conn.query(
        "SELECT skey FROM objects WHERE pkey = ? LIMIT 1",
        [`deviceGrant|${identityHash}`]
      );
      await conn.end();
      if (!rows[0]?.skey) throw new Error("device grant token not found");
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ emailToken: rows[0].skey }));
    } catch (err) {
      res.writeHead(500, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: err.message }));
    }
  })
  .listen(PORT, "0.0.0.0", () => console.log(`contract token sidecar on ${PORT}`));
