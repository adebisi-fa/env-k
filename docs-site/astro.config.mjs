import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

export default defineConfig({
  integrations: [
    starlight({
      title: 'envk',
      description:
        'Self-hosted, end-to-end encrypted secrets management. Architecture, security model, components, and compatibility.',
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
            { label: 'Home', link: '/' },
            { label: 'Download', link: '/download/' },
            { label: 'Why envk exists', link: '/why-envk/' },
          ],
        },
        {
          label: 'Deploy',
          items: [
            { label: 'Overview', link: '/install/' },
            { label: 'Server (binary + MySQL)', link: '/install/server/' },
            { label: 'Docker', link: '/install/docker/' },
            { label: 'Kubernetes', link: '/install/kubernetes/' },
            { label: 'Web UI hosting', link: '/install/web-hosting/' },
          ],
        },
        {
          label: 'Use',
          items: [
            { label: 'Clients', link: '/install/clients/' },
            {
              label: 'How do I . . .',
              items: [
                { label: 'Overview', link: '/guides/how-do-i/' },
                { label: 'Accept an invitation to an org', link: '/guides/how-do-i/accept-invitation/' },
                { label: 'Run the core at login', link: '/guides/how-do-i/run-core-at-login/' },
                { label: 'Manage variables for an App', link: '/guides/how-do-i/manage-app-variables/' },
                { label: 'Protect your own app', link: '/guides/solo-developer/' },
                { label: 'Setup a team app', link: '/guides/team-workflow/' },
              ],
            },
            { label: 'Migrate with an AI agent', link: '/guides/ai-agents/' },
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
            { label: 'Overview', link: '/reference/' },
            { label: 'CLI', link: '/reference/cli/' },
            { label: 'Core process', link: '/reference/core/' },
            { label: 'API server', link: '/reference/server/' },
            { label: 'Runtime fetcher', link: '/reference/source/' },
            { label: 'Desktop', link: '/reference/desktop/' },
            { label: 'Web UI', link: '/reference/web-ui/' },
          ],
        },
        {
          label: 'Project',
          items: [
            { label: 'What’s different', link: '/whats-different/' },
            { label: 'Compatibility', link: '/compatibility/' },
            { label: 'Upstream', link: '/upstream/' },
          ],
        },
      ],
      components: {
        SiteTitle: './src/components/SiteTitle.astro',
      },
      customCss: ['./src/styles/custom.css'],
      credits: true,
    }),
  ],
});
