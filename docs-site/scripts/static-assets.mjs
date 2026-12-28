import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname } from 'node:path'

const assets = '.open-next/assets'
const readJSON = path => JSON.parse(readFileSync(path, 'utf8'))
const { routes } = readJSON('.next/prerender-manifest.json')
const pages = {}

function publish(file, path) {
  mkdirSync(dirname(assets + path), { recursive: true })
  copyFileSync(file, assets + path)
}

publish('.next/server/app/_not-found.html', '/_next/docs/404.html.txt')
const index = readJSON('.next/server/app/search-index.json.body')
mkdirSync(assets + '/_next/search', { recursive: true })
for (const locale of ['en', 'zh']) {
  const data = index.data[locale]
  if (data.type !== 'advanced') throw new Error('Unexpected search index for ' + locale)
  writeFileSync(assets + '/_next/search/' + locale + '.json', JSON.stringify(data))
}

for (const [route, entry] of Object.entries(routes)) {
  if (entry.initialRevalidateSeconds !== false || entry.compute !== 'static') continue
  const file = '.next/server/app' + route
  if (entry.routeType === 'route') {
    if (/^\/(og\/|llms\.mdx\/|llms(-full)?\.txt$|robots\.txt$|sitemap\.xml$)/.test(route)) {
      publish(file + '.body', route)
    }
    continue
  }
  if (entry.srcRoute !== '/[lang]/[[...slug]]') continue

  const path = route.replace(/^\/en(?=\/|$)/, '') || '/'
  const { segmentPaths, headers } = readJSON(file + '.meta')
  const prefix = '/_next/docs' + route
  publish(file + '.html', prefix + '.html.txt')
  publish(file + '.rsc', prefix + '.rsc.txt')
  for (const [index, segment] of segmentPaths.entries()) {
    publish(file + '.segments' + segment + '.segment.rsc', prefix + '.' + index + '.txt')
  }
  pages[path] = { route, segmentPaths, stale: headers['x-nextjs-stale-time'] }
}

if (!pages['/'] || !pages['/zh']) throw new Error('Missing prerendered documentation')
writeFileSync('.open-next/pages.json', JSON.stringify(pages))
console.log('Published %d documentation pages', Object.keys(pages).length)
