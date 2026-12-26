import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import sitemap from '@astrojs/sitemap';

export default defineConfig({
  site: 'https://spinnaker-wind.github.io',
  base: '/canton-dx',
  outDir: './dist',
  markdown: {
    smartypants: false,
  },
  integrations: [
    starlight({
      title: 'canton-dx',
      description: 'Catch Daml privacy bugs before your contracts ship.',
      customCss: [
        './src/styles/tokens.css',
        './src/styles/custom.css',
      ],
      // Header GitHub link (first-client UI fix): Starlight renders `social` links as
      // icons in the header's right-hand group on wide viewports, and in the mobile
      // menu footer (inside the menu flyout) on narrow viewports.
      social: [
        { icon: 'github', label: 'GitHub', href: 'https://github.com/spinnaker-wind/canton-dx' },
      ],
      components: {
        // PageFrame override: adds the mobile menu button and docs navigation flyout
        // to the splash homepage on narrow viewports (see src/components/PageFrame.astro).
        PageFrame: './src/components/PageFrame.astro',
        Footer: './src/components/Footer.astro',
        PageTitle: './src/components/PageTitle.astro',
        SocialIcons: './src/components/SocialIcons.astro',
      },
      tableOfContents: {
        minHeadingLevel: 2,
        maxHeadingLevel: 3,
      },
      pagination: true,
      sidebar: [
        {
          label: 'Start Here',
          items: [
            { label: 'Overview', link: '/' },
            { label: 'Two-minute tour', slug: 'docs/tour' },
            { label: 'About canton-dx', slug: 'docs/about' },
            { label: 'Installation', slug: 'docs/installation' },
            { label: 'Quickstart', slug: 'docs/quickstart' },
          ],
        },
        {
          label: 'Tutorials',
          items: [
            { label: 'Tutorials overview', slug: 'docs/tutorials' },
            { label: '1. Run your first scenario', slug: 'docs/tutorials/01-first-privacy-scenario' },
            { label: '2. Catch a privacy leak', slug: 'docs/tutorials/02-catch-a-privacy-leak' },
            { label: '3. Debug a failing run', slug: 'docs/tutorials/03-debug-a-failing-run' },
          ],
        },
        {
          label: 'How-to guides',
          items: [
            { label: 'How-to overview', slug: 'docs/how-to' },
            { label: 'Test Daml contract visibility', slug: 'docs/how-to/test-daml-contract-visibility' },
            { label: 'Start a new project', slug: 'docs/how-to/new-project' },
            { label: 'Run cdx in CI', slug: 'docs/how-to/run-in-ci' },
            { label: 'Run cdx in a container', slug: 'docs/how-to/run-in-a-container' },
            { label: 'Dry-run a single step', slug: 'docs/how-to/dry-run-a-step' },
            { label: 'Explain a ledger error', slug: 'docs/how-to/explain-an-error' },
            { label: 'Connect an MCP client', slug: 'docs/how-to/mcp-client' },
            { label: 'Coming from EVM and Foundry', slug: 'docs/how-to/coming-from-evm-foundry' },
            { label: 'Cookbook', slug: 'docs/cookbook' },
          ],
        },
        {
          label: 'Concepts',
          items: [
            { label: 'Concepts overview', slug: 'docs/concepts' },
            { label: 'How cdx decides visibility', slug: 'docs/concepts/how-cdx-decides-visibility' },
            { label: 'What cdx does not claim', slug: 'docs/what-cdx-does-not-claim' },
            { label: 'dpm trace interop', slug: 'docs/dpm-trace-interop' },
          ],
        },
        {
          label: 'Reference',
          items: [
            { label: 'Reference overview', slug: 'docs/reference' },
            { label: 'Cheat sheet', slug: 'docs/reference/cheat-sheet' },
            { label: 'CLI reference', slug: 'docs/reference/cli' },
            { label: 'Scenario file format', slug: 'docs/scenario-format' },
            { label: 'Output paths', slug: 'docs/output-paths' },
            { label: 'cdx test exit codes', slug: 'docs/cdx-test-exit-codes' },
            { label: 'cdx matrix', slug: 'docs/cdx-matrix' },
            { label: 'cdx new', slug: 'docs/cdx-new' },
            { label: 'cdx dry-run', slug: 'docs/cdx-dry-run' },
            { label: 'cdx explain', slug: 'docs/cdx-explain' },
            { label: 'MCP server', slug: 'docs/mcp' },
            { label: 'MCP tools reference', slug: 'docs/reference/mcp-tools' },
            { label: 'Schema reference', slug: 'docs/reference/schemas' },
            { label: 'Error catalog reference', slug: 'docs/reference/error-catalog' },
            { label: 'Glossary', slug: 'docs/reference/glossary' },
            { label: 'Troubleshooting', slug: 'docs/troubleshooting' },
            { label: 'FAQ', slug: 'docs/faq' },
          ],
        },
        {
          label: 'Examples',
          items: [
            { label: 'Examples overview', slug: 'examples' },
            { label: 'Vault starter privacy', slug: 'examples/vault-starter-privacy' },
            { label: 'Conformance corpus', slug: 'corpus' },
            { label: 'C-01: Create with observers', slug: 'corpus/c01-create-observers' },
            { label: 'C-02: Choice observers', slug: 'corpus/c02-choice-observers' },
            { label: 'C-03: Nested create', slug: 'corpus/c03-nested-create' },
            { label: 'C-04: Fetch visibility', slug: 'corpus/c04-fetch-visibility' },
            { label: 'C-05: Divulgence and explicit disclosure', slug: 'corpus/c05-divulgence' },
            { label: 'C-09: Multiple actAs parties', slug: 'corpus/c09-multi-actas' },
            { label: 'C-10: Propose-accept workflow', slug: 'corpus/c10-propose-accept' },
            { label: 'C-11: Mutation leak', slug: 'corpus/c11-mutation' },
            { label: 'C-12: Reader rights', slug: 'corpus/c12-any-party-reader' },
          ],
        },
        {
          label: 'Project & Contributing',
          items: [
            { label: 'Documentation index', slug: 'docs' },
            { label: 'Distribution', slug: 'docs/distribution' },
            { label: 'Roadmap', slug: 'docs/roadmap' },
            { label: 'Contributing', slug: 'contributing' },
            { label: 'For contributors: add a corpus case', slug: 'docs/how-to/corpus-cases' },
            { label: 'For contributors: build release files', slug: 'docs/how-to/release-workflow' },
            { label: 'For contributors: CI and process hardening tools', slug: 'docs/ci-process-hardening' },
            { label: 'For contributors: the error catalog', slug: 'docs/error-catalog' },
            { label: 'For contributors: upstream watch', slug: 'docs/upstream-watch' },
            { label: 'Security', slug: 'security' },
            { label: 'Changelog', slug: 'changelog' },
          ],
        },
      ],
    }),
    // Sitemap: Starlight adds @astrojs/sitemap itself, but only with its own
    // defaults, which list the HTML pages and not public/llms.txt. When the
    // config already lists an integration named "@astrojs/sitemap", Starlight
    // does not add a second one, so this entry replaces it. It keeps the same
    // defaults and adds llms.txt through the sitemap integration's customPages
    // option. @astrojs/sitemap is already installed as a dependency of
    // @astrojs/starlight (see package-lock.json), so no new package is needed.
    // The site is not multilingual, so Starlight's i18n sitemap options do not
    // apply here.
    sitemap({
      customPages: ['https://spinnaker-wind.github.io/canton-dx/llms.txt'],
    }),
  ],
});
