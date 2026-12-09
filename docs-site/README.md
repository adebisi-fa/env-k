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

Production is the Cloudflare Pages project **`envk-docs`**, served at
`https://env-k.dev` (the zone is on the same Cloudflare account, so the custom
domain needs no manual DNS). The build is plain static output — no server,
database, or environment variables:

```bash
cd docs-site && npm run build
npx wrangler pages deploy dist --project-name envk-docs
```

`wrangler login` once beforehand (browser OAuth). Any static host would work
(GitHub Pages, S3/R2 — publish `docs-site/dist`), but the installers' canonical
URLs assume `env-k.dev` is this project.

## Structure

```text
docs-site/
  astro.config.mjs        # Starlight config: title, sidebar, search, theme
  src/content/docs/       # one Markdown/MDX file per page
  src/components/         # architecture + trust-boundary diagrams
  src/styles/custom.css   # envk palette and typography overrides
  src/components/SiteTitle.astro  # envk. wordmark; k and dot are orange
  public/favicon.svg      # e. app-icon tile for browsers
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

## Installer scripts

`public/{cli,server,source,web-ui}/install.sh` are the canonical installers,
served at `https://env-k.dev/<artifact>/install.sh` (the domain is the docs
root). They are plain static files — edit here, the docs deploy publishes
them. Keep the minisign keys in sync with `minisign*.pub` at the repository
root.

## Editorial rule

The product brand is **envk**. “EnvKey-compatible” describes the protocol and
upstream lineage. Keep machine identifiers such as `envkey/api/*`, `ENVKEY`,
and the `envkey-source` alias intact; they are compatibility contracts, not
branding.
