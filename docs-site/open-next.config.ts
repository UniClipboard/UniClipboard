import { defineCloudflareConfig, type OpenNextConfig } from '@opennextjs/cloudflare'

const config: OpenNextConfig = {
  ...defineCloudflareConfig(),
  buildCommand: process.env.NEXT_PUBLIC_SITE_URL
    ? 'bun run cf:next-build'
    : 'cross-env NEXT_PUBLIC_SITE_URL=https://docs.uniclipboard.app bun run cf:next-build',
}

export default config
