// The Hotline docs site, built with Starlight (decided with Peter on 2026-12-19).
// It is published at GitHub's free address for this repository, so every
// page lives under /hotline/.
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightOpenAPI, { createOpenAPISidebarGroup } from 'starlight-openapi';

// The pages of the control plane's API, made from its OpenAPI file.
const controlPlaneAPI = createOpenAPISidebarGroup();

const github = 'https://github.com/hotlinehq/hotline';

export default defineConfig({
  site: 'https://hotlinehq.github.io',
  base: '/hotline',
  integrations: [
    starlight({
      title: 'hotline',
      description:
        'Hotline sits between your services and vendor APIs. It forwards every call unchanged and records how it went.',
      // Proves to Google Search Console that we own this site, so we can send
      // it the page list and see how the site shows up in search. Not a secret.
      head: [
        {
          tag: 'meta',
          attrs: { name: 'google-site-verification', content: 'jWqD1iUVVHIrOkFqUe1UP2PuGMw_jkgaOCByWS6I11c' },
        },
        // The picture chat apps and social sites show when someone shares a link.
        // Made from the logo; it must be a full address, not a path.
        { tag: 'meta', attrs: { property: 'og:image', content: 'https://hotlinehq.github.io/hotline/og-card.png' } },
        { tag: 'meta', attrs: { property: 'og:image:alt', content: 'Hotline: keep vendor APIs in check' } },
      ],
      social: [{ icon: 'github', label: 'GitHub', href: github }],
      editLink: { baseUrl: `${github}/edit/main/site/` },
      components: { PageTitle: './src/components/PageTitle.astro' },
      plugins: [
        starlightOpenAPI([
          {
            base: 'reference/control-plane-api',
            schema: '../src/hotline-control-plane/internal/adminapi/openapi.yaml',
            sidebar: { label: 'Control plane API', group: controlPlaneAPI, operations: { badges: true } },
          },
        ]),
      ],
      customCss: ['@fontsource-variable/inter', './src/styles/hotline.css'],
      sidebar: [
        {
          label: 'Start here',
          items: [{ label: 'Your first recorded call', slug: 'start/first-call' }],
        },
        {
          label: 'Reference',
          items: [
            { label: 'Where each field comes from', slug: 'reference/lineage' },
            { label: 'Metrics Hotline sends', slug: 'reference/metrics' },
            controlPlaneAPI,
          ],
        },
        {
          // Pages not written for the site yet: they open the docs on GitHub.
          label: 'More, on GitHub',
          items: [
            { label: 'All docs', link: `${github}/tree/main/docs#readme`, attrs: { target: '_blank' } },
            { label: 'A full config', link: `${github}#a-full-config`, attrs: { target: '_blank' } },
            { label: 'Marks in a vendor spec', link: `${github}/blob/main/docs/spec-marks.md`, attrs: { target: '_blank' } },
            { label: 'The shop example on AWS', link: `${github}/blob/main/examples/aws-shop/README.md`, attrs: { target: '_blank' } },
          ],
        },
      ],
    }),
  ],
});
