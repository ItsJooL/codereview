import { createRequire } from 'node:module';

const require = createRequire(`${process.env.PLAYWRIGHT_TEST_ROOT}/package.json`);
const { defineConfig } = require('@playwright/test');

export default defineConfig({
  testDir: './tests/browser',
  timeout: 30_000,
  use: { browserName: 'chromium', headless: true }
});
