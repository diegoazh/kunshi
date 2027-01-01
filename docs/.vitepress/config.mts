import { defineConfig } from 'vitepress'

export default defineConfig({
  title: 'kunshi',
  description: 'Run gentle-ai in every profile.',
  lang: 'en-US',
  base: '/kunshi/',
  cleanUrls: true,
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/kunshi/brand/icon.svg' }],
    ['link', { rel: 'icon', href: '/kunshi/brand/favicon.ico', sizes: 'any' }],
    ['link', { rel: 'apple-touch-icon', href: '/kunshi/brand/icon-180.png' }],
    ['link', { rel: 'describedby', type: 'text/markdown', href: '/kunshi/llms.txt' }],
  ],
  lastUpdated: false,
  themeConfig: {
    logo: '/brand/icon.svg',
    search: { provider: 'local' },
    nav: [
      { text: 'Guide', link: '/' },
      { text: 'Commands', link: '/commands' },
      { text: 'Security', link: '/security' },
    ],
    sidebar: [
      {
        text: 'Getting started',
        items: [
          { text: 'Introduction', link: '/' },
          { text: 'Install and uninstall', link: '/install' },
          { text: 'Quick start', link: '/quick-start' },
        ],
      },
      {
        text: 'Using it',
        items: [
          { text: 'Configuration', link: '/configuration' },
          { text: 'Commands', link: '/commands' },
          { text: 'Backups and restore', link: '/backups-and-restore' },
        ],
      },
      {
        text: 'Understanding it',
        items: [
          { text: 'How it works', link: '/how-it-works' },
          { text: 'Security', link: '/security' },
          { text: 'Testing', link: '/testing' },
        ],
      },
      {
        text: 'More',
        items: [
          { text: 'FAQ and troubleshooting', link: '/faq' },
          { text: 'Roadmap', link: '/roadmap' },
        ],
      },
    ],
    socialLinks: [
      { icon: 'github', link: 'https://github.com/diegoazh/kunshi' },
    ],
    footer: {
      message:
        'kunshi is an independent community tool. It is not affiliated with, endorsed by, or supported by Gentle AI or its maintainers. Gentle AI™ is a trademark of Alan Buscaglia.',
      copyright: 'MIT License',
    },
  },
})
