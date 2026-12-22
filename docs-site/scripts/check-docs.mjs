#!/usr/bin/env node
// 文档一致性巡检：
//   1. zh/ 与 en/ 必须 1:1 对齐（同名 .mdx）
//   2. MDX 中的相对链接 (./foo#bar) / (../foo#bar) 与 <Card href="./..."> 的目标文件存在，且锚点（slug）能在目标文件的 heading 中匹配
//   3. 全文不应再出现裸 autolink <https://...>（MDX 3 会把它当 JSX 解析）
//   4. 所有引用的图片 (![...](/images/...) 或 src="/images/...") 必须存在于 docs-site/public/
//   5. 禁止残留未填充的截图占位符（待截图占位符 / Screenshot Placeholder）
//   6. 对 docs-site/public/images/docs/ 下未被任何 zh/ 或 en/ 页面引用的孤立图片给出 Warning（非阻断）
//
// 用法：
//   bun run check:docs
//   或：node docs-site/scripts/check-docs.mjs [--root <docs-site-dir>]
//
// 退出码 0 = 全绿；1 = 有错误。

import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, normalize, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import GithubSlugger from 'github-slugger'

const __dirname = dirname(fileURLToPath(import.meta.url))

function parseRootArg(argv) {
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === '--root' && argv[i + 1]) {
      return resolve(argv[i + 1])
    }
    if (argv[i].startsWith('--root=')) {
      return resolve(argv[i].slice('--root='.length))
    }
  }
  return resolve(__dirname, '..')
}

const SITE_ROOT = parseRootArg(process.argv.slice(2))
const DOCS_ROOT = join(SITE_ROOT, 'content', 'docs')
const PUBLIC_ROOT = join(SITE_ROOT, 'public')
const DOCS_IMAGES_ROOT = join(PUBLIC_ROOT, 'images', 'docs')
const LANGS = ['en', 'zh']

const errors = []
const warnings = []

function walkMdx(dir) {
  const out = []
  for (const ent of readdirSync(dir)) {
    const p = join(dir, ent)
    const s = statSync(p)
    if (s.isDirectory()) out.push(...walkMdx(p))
    else if (p.endsWith('.mdx')) out.push(p)
  }
  return out
}

function walkFiles(dir) {
  const out = []
  if (!existsSync(dir)) return out
  for (const ent of readdirSync(dir)) {
    if (ent.startsWith('.')) continue
    const p = join(dir, ent)
    const s = statSync(p)
    if (s.isDirectory()) out.push(...walkFiles(p))
    else if (s.isFile()) out.push(p)
  }
  return out
}

function stripFencedCodeBlocks(src) {
  const lines = src.split('\n')
  const out = []
  let fenceChar = null
  let fenceLen = 0
  for (const line of lines) {
    const trimmed = line.trimStart()
    if (!fenceChar) {
      const open = trimmed.match(/^(`{3,}|~{3,})/)
      if (open) {
        fenceChar = open[1][0]
        fenceLen = open[1].length
        out.push('')
        continue
      }
      out.push(line)
    } else {
      const closeRe = new RegExp(`^${fenceChar}{${fenceLen},}\\s*$`)
      if (closeRe.test(trimmed)) {
        fenceChar = null
        fenceLen = 0
      }
      out.push('')
    }
  }
  return out.join('\n')
}

function stripInlineCode(text) {
  // Replace inline code spans (`...`, ``...``) with spaces so code samples
  // don't trigger link, Card, image, or bare-autolink checks.
  return text.replace(/(`+)([\s\S]*?)\1/g, match => match.replace(/[^\n]/g, ' '))
}

function isWithinDir(targetPath, rootDir) {
  return targetPath === rootDir || targetPath.startsWith(rootDir + sep)
}

function decodeAnchorSafe(anchor) {
  try {
    return decodeURIComponent(anchor)
  } catch {
    return anchor
  }
}

// ---------- 1) zh / en 镜像 ----------
const langPages = Object.fromEntries(
  LANGS.map(l => [l, walkMdx(join(DOCS_ROOT, l)).map(p => relative(join(DOCS_ROOT, l), p))])
)

for (const lang of LANGS) {
  const other = LANGS.find(l => l !== lang)
  if (!other) continue
  for (const page of langPages[lang]) {
    if (!langPages[other].includes(page)) {
      errors.push(`mirror: ${lang}/${page} 没有对应的 ${other}/${page}`)
    }
  }
}

// ---------- 2) 锚点解析 ----------
function extractHeadings(filePath) {
  const src = readFileSync(filePath, 'utf8')
  // 跳过 frontmatter
  const m = src.match(/^---\r?\n[\s\S]*?\r?\n---\r?\n/)
  const body = m ? src.slice(m[0].length) : src

  // 跳过 fenced code blocks（避免把代码里的 ## 当 heading）
  const stripped = stripFencedCodeBlocks(body)

  const slugger = new GithubSlugger()
  const slugs = new Set()
  for (const line of stripped.split('\n')) {
    const h = line.match(/^(#{1,6})\s+(.+?)\s*$/)
    if (!h) continue
    const text = h[2]
      // 把 markdown 行内格式剥掉，保留可见文本
      .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
      .replace(/`([^`]+)`/g, '$1')
      .replace(/\*\*([^*]+)\*\*/g, '$1')
      .replace(/\*([^*]+)\*/g, '$1')
      .replace(/(^|[^\w])_([^_]+)_(?=[^\w]|$)/g, '$1$2')
    slugs.add(slugger.slug(text, false))
  }
  return slugs
}

const headingCache = new Map()
function headingsFor(filePath) {
  if (!headingCache.has(filePath)) headingCache.set(filePath, extractHeadings(filePath))
  return headingCache.get(filePath)
}

function checkRelativeLink(lang, rel, filePath, target, anchor, kind) {
  const fileDir = dirname(filePath)
  const rawResolved = normalize(join(fileDir, target))
  const expectedRoot = join(DOCS_ROOT, lang)

  const candidates = []
  if (rawResolved.endsWith('.mdx')) {
    candidates.push(rawResolved)
  } else {
    const trimmed = rawResolved.endsWith(sep) ? rawResolved.slice(0, -1) : rawResolved
    candidates.push(trimmed + '.mdx')
    candidates.push(join(trimmed, 'index.mdx'))
  }

  if (!candidates.some(c => isWithinDir(c, expectedRoot))) {
    warnings.push(`${lang}/${rel}: ${kind}逃出同语言树：${target}`)
    return
  }

  let resolved = null
  for (const candidate of candidates) {
    if (!isWithinDir(candidate, expectedRoot)) continue
    try {
      if (statSync(candidate).isFile()) {
        resolved = candidate
        break
      }
    } catch {
      // try next candidate
    }
  }

  if (!resolved) {
    errors.push(`${lang}/${rel}: ${kind}目标文件不存在 → ${target}`)
    return
  }

  if (anchor) {
    const slugs = headingsFor(resolved)
    const decoded = decodeAnchorSafe(anchor)
    if (!slugs.has(anchor) && !slugs.has(decoded)) {
      errors.push(
        `${lang}/${rel}: ${kind}锚点 #${anchor} 在 ${relative(DOCS_ROOT, resolved)} 中不存在`
      )
    }
  }
}

// 提取 MDX 中所有 (./.. 或 ../) 开头的相对链接，可带 #anchor
const REL_LINK = /(?<!!)\]\(((?:\.{1,2})\/[^\s)]*?)(?:#([^\s)]+))?\)/g
// 提取 <Card ... href="./..." /> 或 href='../...'
const CARD_TAG = /<Card\b[\s\S]*?>/g
const HREF_ATTR = /\bhref\s*=\s*(?:"([^"]+)"|'([^']+)')/
// 提取图片引用：![...](/images/...) 与 src="/images/..."
const MD_IMAGE = /!\[[^\]]*\]\((\/images\/[^)\s"']+)/g
const SRC_IMAGE = /\bsrc\s*=\s*(?:"(\/images\/[^"]+)"|'(\/images\/[^']+)')/g
// 未填充的截图占位符
const PLACEHOLDER_RE = /待截图占位符|Screenshot\s+Placeholder/i

const referencedImages = new Set()

function checkImageRef(lang, rel, rawImagePath) {
  const cleanPath = rawImagePath.split(/[?#]/)[0]
  if (!cleanPath.startsWith('/images/')) return
  referencedImages.add(cleanPath)

  const resolved = resolve(PUBLIC_ROOT, cleanPath.slice(1))
  if (!isWithinDir(resolved, PUBLIC_ROOT)) {
    errors.push(`${lang}/${rel}: 图片路径越界 → ${cleanPath}`)
    return
  }
  try {
    if (!statSync(resolved).isFile()) {
      errors.push(`${lang}/${rel}: 图片文件不存在 → ${cleanPath}`)
    }
  } catch {
    errors.push(`${lang}/${rel}: 图片文件不存在 → ${cleanPath}`)
  }
}

for (const lang of LANGS) {
  for (const rel of langPages[lang]) {
    const filePath = join(DOCS_ROOT, lang, rel)
    const src = readFileSync(filePath, 'utf8')
    const withoutFences = stripFencedCodeBlocks(src)
    const prose = stripInlineCode(withoutFences)

    // 3) bare autolink 检查（MDX 3 兼容性）
    if (/<https?:\/\//.test(prose)) {
      errors.push(
        `${lang}/${rel}: 含裸 autolink <https://...>，MDX 3 会按 JSX 解析。改成 [text](url)`
      )
    }

    // 4) 截图占位符检查（在代码块外禁止残留）
    if (PLACEHOLDER_RE.test(withoutFences)) {
      errors.push(
        `${lang}/${rel}: 包含未填充的截图占位符（待截图占位符 / Screenshot Placeholder）`
      )
    }

    // 5) Markdown 相对链接与锚点检查
    let match
    REL_LINK.lastIndex = 0
    while ((match = REL_LINK.exec(prose))) {
      const [, target, anchor] = match
      checkRelativeLink(lang, rel, filePath, target, anchor, '链接')
    }

    // 6) <Card href="./..."> / href="../..." 检查
    CARD_TAG.lastIndex = 0
    while ((match = CARD_TAG.exec(prose))) {
      const hrefMatch = match[0].match(HREF_ATTR)
      if (!hrefMatch) continue
      const href = hrefMatch[1] ?? hrefMatch[2] ?? ''
      if (!href.startsWith('./') && !href.startsWith('../')) continue
      const hashIdx = href.indexOf('#')
      const target = hashIdx >= 0 ? href.slice(0, hashIdx) : href
      const anchor = hashIdx >= 0 ? href.slice(hashIdx + 1) : undefined
      checkRelativeLink(lang, rel, filePath, target, anchor, 'Card 链接')
    }

    // 7) 图片存在性检查
    MD_IMAGE.lastIndex = 0
    while ((match = MD_IMAGE.exec(prose))) {
      checkImageRef(lang, rel, match[1])
    }
    SRC_IMAGE.lastIndex = 0
    while ((match = SRC_IMAGE.exec(prose))) {
      checkImageRef(lang, rel, match[1] ?? match[2])
    }
  }
}

// ---------- 8) 孤立图片检查（Warning，非阻断） ----------
for (const imgPath of walkFiles(DOCS_IMAGES_ROOT)) {
  const webPath = '/' + relative(PUBLIC_ROOT, imgPath).split(sep).join('/')
  if (!referencedImages.has(webPath)) {
    warnings.push(`orphan-image: ${webPath} 未被任何 zh/ 或 en/ 页面引用`)
  }
}

// ---------- 报告 ----------
if (warnings.length) {
  console.warn('Warnings:')
  for (const w of warnings) console.warn('  ' + w)
}

if (errors.length) {
  console.error('Errors:')
  for (const e of errors) console.error('  ' + e)
  console.error(`\n${errors.length} error(s).`)
  process.exit(1)
}

console.log(
  `OK — ${LANGS.map(l => `${langPages[l].length} ${l} pages`).join(', ')}, links, cards, images, and placeholders check passed.`
)
