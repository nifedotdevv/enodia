// @ts-check
import { defineConfig } from 'astro/config';

export default defineConfig({
  // Inline the page's CSS: one request less on the critical path.
  build: { inlineStylesheets: 'always' },
  compressHTML: true,
  devToolbar: { enabled: false },
});
