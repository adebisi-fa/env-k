import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

export default defineConfig({
  integrations: [
    starlight({
      title: 'envk',
      description:
        'Self-hosted, end-to-end encrypted secrets management. Architecture, security model, components, and compatibility.',
      logo: {
        light: './src/assets/logo-light.svg',
        dark: './src/assets/logo-dark.svg',
        alt: 'envk',
      },
      favicon: '/favicon.svg',
      social: [
        {
          icon: 'github',
          label: 'GitHub',
          href: 'https://github.com/adebisi-fa/env-k',
        },
      ],
      sidebar: [
        {
          label: 'Start here',
          items: [
            { label: 'Overview', link: '/' },
            { label: 'Why envk exists', link: '/why-envk/' },
          ],
        },
        {
          label: 'Architecture',
          items: [
            { label: 'How it works', link: '/architecture/' },
            { label: 'Components', link: '/components/' },
            { label: 'Security model', link: '/security/' },
          ],
        },
        {
          label: 'Reference',
          items: [
            { label: 'What’s different', link: '/whats-different/' },
            { label: 'Compatibility', link: '/compatibility/' },
            { label: 'Upstream', link: '/upstream/' },
          ],
        },
      ],
      customCss: ['./src/styles/custom.css'],
      credits: true,
    }),
  ],
});
