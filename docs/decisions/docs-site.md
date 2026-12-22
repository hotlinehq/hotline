# Docs site decisions (Peter, 2026-12-19)

The plan and the look of other docs it was compared with: `github-pages/spike.md` in the project files.

1. **GitHub Pages, at GitHub's free address**: https://hotlinehq.github.io/hotline/. No custom domain. Built and published by `.github/workflows/docs-site.yml` on every push to `main` that changes the site; pull requests only build it.
2. **Starlight** (Astro's docs theme) builds it, from `site/`. It was picked over Zensical (the successor of Material for MkDocs), VitePress and Docusaurus because its home page and colours are easy to make look like the README picture, and it has search and a sidebar built in.
   - Revisit if the site stays plain Markdown with no home page work: Zensical needs less setup.
3. **A calm look** (Peter, 2026-12-19, after a first try in the picture's colours and a second in black): dark slate text on white, slate greys for borders and callouts, teal buttons and wordmark, Inter and a monospace font for code. One accent, the teal of the picture (`#0e7490`), marks links, the current page and checkpoints, and nothing else (Q3, after comparing Tailwind, Bun, Supabase and Biome, which each keep one brand colour). Other colour is only in the README picture itself, shown on the home page under "How it works" and copied from `docs/architecture/hotline-proxy.svg` at build time so there is one copy. The home page opens with what Hotline prints for each call.
4. **Pages are written for people using Hotline, in Stream's style** (getstream.io's docs): tutorials build one working thing from nothing, one command or file per step, and each step ends with "Checkpoint: you should see ...", copied from a real run. Steps are numbered in the left margin, commands sit in boxes titled "Terminal", and a line above each title says where the page sits. `docs/` stays the notes for people building Hotline and is not shown as is.
5. **First version: the home page and one tutorial**, "Your first recorded call". Other pages link to `docs/` on GitHub until they are written.
   - Revisit if the style is settled: then write the next tutorials together (Grafana, signed records, Kubernetes, AWS).
6. **Headline: "Keep vendor APIs in check"** (Peter, 2026-12-19, Q4). Hotline checks calls against the vendor's spec today and will track SLAs (the uptime and speed a vendor promises) and page someone when they break, so the headline says control, not only watching. It promises no blocking, as Hotline never stops a call. It was picked over "See every vendor call" (only watching), "Hold vendors to their contract" and "Govern every vendor call" (sounds like blocking).
   - Revisit if readers find it vague about what Hotline checks; then "Hold vendors to their contract" says it more exactly.
7. **The lineage lives on the site** (Peter, 2026-12-19, Q5): the page "Where each field comes from" shows the canvas inside the site's look, at the full width beside the sidebar, with a full screen button, and reads `docs/architecture/data/openlineage.json`, copied at build time like the picture. The old `lineage.html` is gone, so there is one page to keep. A message is picked from a list, not from a row of buttons, as there are about twenty.
   - Revisit if the canvas feels cramped beside the sidebar; then give the page the whole window.
8. **The favicon is the Hotline logo**, the same drawing as the Capture app's icon (Peter, 2026-12-19).
9. **The control plane's API is on the site** (Peter, 2026-12-21 and 2026-12-22), under Reference: a page for each operation, with its fields, the role it needs and an example call. `starlight-openapi` makes them at each build from `openapi.yaml`, the file the program's own code is made from, so they cannot fall behind it. A change of that file builds and publishes the site too. The first page says that the control plane has no release yet.
   - The price: 75 more packages in the site's build, none in the control plane. The code colours moved to `site/ec.config.mjs`, the only place the plugin reads them. `form-data`, which it brings in, is held at a version without a known hole by `overrides` in `package.json`.
   - Revisit if several versions of the control plane are in use at once: then the site needs a reference for each.

## Tripwires

- Confirmation: the scenario `docs-site` in `src/hotline-proxy/internal/proxy/features/decisions.feature` checks that the site is built for the `/hotline` address and that `docs-site.yml` starts only on main, by hand, or on pull requests that change the site.
- Revisit if the project gets its own domain, or the site outgrows one tutorial and Starlight's home page no longer fits.
