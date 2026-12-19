# The Hotline docs site

Built with [Starlight](https://starlight.astro.build) and published at https://hotlinehq.github.io/hotline/ by `.github/workflows/docs-site.yml`. Decisions: [docs/decisions/docs-site.md](../docs/decisions/docs-site.md).

To see it on your computer, with Node 22.23.4 or newer:

```
cd site
npm ci
npm run dev
```

Then open http://localhost:4321/hotline/. Pages live in `src/content/docs/`, the colours and fonts in `src/styles/hotline.css`.
