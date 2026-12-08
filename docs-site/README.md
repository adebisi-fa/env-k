# envk documentation site

A single-page, dependency-free static site explaining what envk is, why the
fork exists, how the components fit together, and what stays compatible with
upstream EnvKey.

## Preview

```bash
cd docs-site
python3 -m http.server 4173
# open http://127.0.0.1:4173/
```

There is no build step. `index.html`, `styles.css`, `app.js`, and
`favicon.svg` are the whole site.

## Deploy

The folder is plain static output. Any of these work:

- **Cloudflare Pages**: connect the repo, set the root directory to
  `docs-site`, leave the build command empty, output directory `.`.
- **GitHub Pages**: publish the `docs-site` folder to the Pages branch.
- **S3/R2**: upload the four files; set `index.html` as the index document.

No environment variables, secrets, server process, or database are required.

## Editing

- Content lives in `index.html`.
- The palette and layout live in `styles.css`; the `data-theme="dark"` block
  controls dark mode.
- `app.js` only handles the theme toggle, scrollspy, and request-flow tabs.
- Keep machine identifiers (`envkey/api/*`, `ENVKEY`, `envkey-source`) out of
  brand copy unless they are being discussed as compatibility contracts.
