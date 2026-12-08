# envk documentation site

A small, static Astro Starlight site explaining what envk is, why the fork
exists, how the components fit together, and what stays compatible with
upstream EnvKey.

## Preview

```bash
cd docs-site
npm install
npm run dev
# open the URL Astro prints (usually http://localhost:4321/)
```

## Build

```bash
npm run build
npm run preview
```

The static output is written to `docs-site/dist/`. Search is indexed at build
time with Pagefind; it is available in the built site and in `npm run preview`.

## Deploy

The build is plain static output. No server, database, or environment variables
are required.

- **Cloudflare Pages**: root directory `docs-site`, build command
  `npm run build`, output directory `dist`.
- **GitHub Pages**: run `npm run build` and publish `docs-site/dist`.
- **S3/R2**: upload `docs-site/dist`; set `index.html` as the index document.

## Structure

```text
docs-site/
  astro.config.mjs        # Starlight config: title, sidebar, search, theme
  src/content/docs/       # one Markdown/MDX file per page
  src/components/         # architecture + trust-boundary diagrams
  src/styles/custom.css   # envk palette and typography overrides
  src/assets/logo-*.svg   # envk mark, light/dark variants
  public/favicon.svg      # app-icon tile for browsers
  public/mark.svg         # hero watermark
```

Pages:

- `index.mdx` — overview
- `why-envk.md` — why the fork exists
- `architecture.mdx` — request flow and runtime fetch
- `components.mdx` — UI, desktop, core process, CLI, server, database, SDKs
- `security.mdx` — encryption boundary
- `whats-different.mdx` — operational differences from upstream
- `compatibility.mdx` — machine identifiers that stay stable
- `upstream.mdx` — credit, license, and links

## Editorial rule

The product brand is **envk**. “EnvKey-compatible” describes the protocol and
upstream lineage. Keep machine identifiers such as `envkey/api/*`, `ENVKEY`,
and `envkey-source` intact; they are compatibility contracts, not branding.
